# Diseño de Crisol

Este documento explica cómo está hecho Crisol y por qué. Lo que ya funciona
y lo que falta está al final, sin adornos.

## El problema

Un analizador estático sigue los datos que llegan de fuera (un formulario,
una dirección, una cookie) hasta los puntos donde hacen daño: la página que
se le devuelve al navegador, una consulta a la base de datos. Cuando en el
camino hay una función de limpieza que el analizador conoce, como
`htmlspecialchars`, no avisa. Cuando la función la escribió el propio
proyecto, el analizador no sabe qué hace y tiene dos salidas, las dos malas:

- **Confiar en ella.** Si la función está mal hecha, la falla queda oculta.
- **No confiar.** Avisa cada vez que se usa. En proyectos grandes son cientos
  de alarmas, casi todas falsas, y quien las revisa deja de leerlas.

En las mediciones previas sobre proyectos que el analizador no había visto,
de 242 alarmas revisadas solo 2 eran fallas reales. El trabajo de separar
unas de otras hoy lo hace una persona, función por función.

## La idea

Una función de limpieza se puede **ejecutar**. No hace falta opinar sobre
ella: se le entregan miles de entradas de ataque y se mira qué devuelve.
Si alguna salida logra salirse del lugar donde el proyecto la escribe, la
función está rota y hay una entrada concreta que lo demuestra. Si ninguna lo
logra, la función resistió esa batería en ese lugar.

La regla que ordena todo el diseño es esta:

> El modelo propone, la ejecución decide.

El modelo de lenguaje sirve para lo que la ejecución no puede hacer sola:
leer una función y decir para qué la escribió su autor, cómo se la llama y,
si está rota, proponer un arreglo. Nunca descarta una alarma y nunca
aprueba un arreglo. Las dos cosas las decide una prueba que se puede repetir.

Para qué fue escrita una función tampoco se toma de una sola respuesta. El
modelo lee también el comentario que el autor dejó encima y copia las palabras
que lo muestran; si esas palabras no están en el código, se descartan. Cuando
una defensa no cumple, se le pregunta otra vez y de otra forma para qué se
escribió. Si las dos lecturas no coinciden, la función sale como dudosa y no
como rota. Además se le pasan textos inofensivos, como dos líneas o una
dirección: si con ellos ya escribe etiquetas propias, esta prueba no la juzga.

## Las piezas

```
proyecto PHP
    │
    ▼
 sink-php ──────────► alarmas + funciones del proyecto por las que pasó
    │                 el dato de cada alarma, y por cuál parámetro
    ▼
 lugares de uso ────► dónde escribe el proyecto el resultado: cuerpo de la
    │                 página, atributo entre comillas, texto de un script…
    ▼
 modelo ────────────► para qué es la función y cómo llamarla
    │
    ▼
 banco de pruebas ──► la función real, en un contenedor sin red,
    │                 contra 24 431 entradas de ataque
    ▼
 oráculo ───────────► por cada lugar: ¿alguna salida se sale del lugar?
    │
    ├─ resiste ─────► regla para sink-php: sus alarmas dejan de salir
    └─ se rompe ────► entrada que la rompe + arreglo propuesto y probado
    ▼
 segunda pasada de sink-php + informe
```

### El analizador (sink-php)

Crisol no analiza código: usa [sink-php](https://github.com/santyxswc/sink-php),
que recibió dos cambios para esto.

- `scan --format candidates` escribe, en JSON, las funciones del proyecto por
  las que pasó el dato de cada alarma: dónde están declaradas y por cuál
  parámetro entró el dato. Sin el parámetro la prueba sería engañosa: una
  función llamada con un argumento de menos puede devolver vacío y parecer
  segura.
- En una regla, `declared: true` dice que la entrada habla de una función
  que el programa declara, y solo del argumento que se nombra. Así Crisol
  puede decirle al analizador «el primer argumento de `esc` sale limpio» sin
  tocar lo demás que el analizador ya sabe de esa función.

### Lugares de uso

El mismo texto es inofensivo en un lugar y peligroso en otro. `" onfocus=…`
no hace nada en el cuerpo de la página y rompe un atributo entre comillas
dobles. Por eso una función no «es segura»: resiste o no en un lugar.

Crisol reconoce nueve lugares leyendo el HTML alrededor del punto de salida
con un autómata: cuerpo, atributo entre comillas dobles, entre comillas
simples y sin comillas, texto de un script entre comillas dobles y simples,
valor completo de un script, y manejador de eventos entre comillas dobles y
simples. Cuando no puede
determinar el lugar no lo adivina: lo marca como desconocido.

El autómata lee el archivo de arriba abajo, una sola vez, y lee seguidas las
ramas de una condición. Después lee los textos que el propio `echo` escribe
antes del dato: en `echo '<a class="' . esc($x) . '">'` el lugar es el atributo.
Lo mismo vale para las variables dentro de una cadena y para los heredoc.
`printf` y `sprintf` no se leen.

De los bloques de PHP anteriores solo mira los textos literales. En el cuerpo
de la página no cambian nada si cada expresión cierra las etiquetas que abre,
como `'<div id="' . $id . '">'`, se escriba o no y en el orden que sea. Si una
deja algo a medias, de ahí en adelante responde «desconocido».

El lugar vale para lo que la función devuelve solo si el `echo` lo escribe tal
cual: una llamada directa, o una variable que recibe esa llamada una única vez
y no se toca más. En `echo armarLista(esc($x))`, o cuando una variable junta
HTML en varios pasos, el dato puede quedar dentro de un atributo o de un script
que no se ve desde ahí, y el lugar es desconocido.

El valor completo es el de `var a = <?= json_encode($x) ?>;`: el código espera
ahí un valor y lo que sigue cierra la expresión. Lo que se escribe tiene que
ser un solo valor literal, con sus propias comillas, o palabras y números
sueltos, que no ejecutan nada. Una función hecha para
HTML no sirve en ese lugar: `alert(1)` no tiene ningún carácter que ella cambie.
En ese caso Crisol lo muestra y no propone un arreglo de la función, porque lo
que hay que cambiar es el uso.

También es desconocido dentro de comentarios, de estilos y del resto del código
de un script; al comienzo de una dirección como la de `href`, donde
cabría un `javascript:`; en un archivo que no empieza la página, porque depende
de quién lo incluya, y en una función, porque depende de quién la llame.

Con `-fragments-in-body` se suponen dos cosas, que hay que comprobar en el
proyecto: que esos archivos se incluyen o se responden como texto de la página,
y que las funciones que escriben se llaman ahí, nunca con una etiqueta, un
atributo o un script a medio escribir. El informe dice que se supuso.

`crisol places` cuenta los lugares de un proyecto y los motivos de los
desconocidos.

### El banco de pruebas

La función se ejecuta tal como está en el proyecto, en un contenedor que se
crea para la prueba y se borra después: sin red, con el sistema de archivos
de solo lectura, sin privilegios, con usuario sin permisos y con memoria,
procesador y número de procesos limitados. El código de un proyecto ajeno no
es de confianza y se trata así.

Si la función llama a otras del proyecto, se cargan desde el código real del
proyecto. Nada se inventa, tampoco por parte del modelo: no se le pide código
para definir constantes ni variables, porque serían valores supuestos, y un
veredicto que depende de una suposición no es un hecho.

Una prueba a la que le falta una pieza no cuenta. Se toleran hasta un 1 % de
entradas que terminan en error cuando el error es de la propia función, como
una excepción que ella lanza. Nunca se tolera el que dice que falta algo: una
función, un método, una clase, una constante, o una variable, una clave o una
propiedad que la función lee y la prueba no tiene. Si lo que falta es una
función, o un método estático de la misma clase, y el proyecto la declara una
sola vez, se carga y se repite la prueba entera, porque puede que solo algunas
entradas la llamen. Si lo que falta es una constante, se carga solo cuando el
proyecto le da un valor escrito tal cual (un número, un texto, `true`, o
constantes de PHP como `ENT_QUOTES`) y ese valor es el mismo en todas sus
definiciones. En cualquier otro caso la función queda sin probar y el informe
lo dice. Los arreglos propuestos se juzgan igual.

Antes de ejecutar nada se lee el código de la función, y de cada una que se
carga con ella. Si lee por su cuenta el estado del programa (`global`,
`$GLOBALS`, `$_GET` y las demás variables de la petición, `static::$` o
`self::$`, `ini_get`, `getenv`, `constant` o `defined`) no se ejecuta: con
esos valores vacíos se probaría otra función. Aparece aparte en el informe y
sus alarmas se mantienen.

Cada entrada tiene un límite de tiempo y de largo del resultado, y la salida
de toda la prueba tiene un tope. El contenedor protege al equipo del código
que se prueba, pero no protege los resultados de él: un código hecho a
propósito para falsificarlos corre en el mismo proceso de PHP que la prueba.

La batería son 24 431 entradas: 75 ataques base, sus variantes de
codificación y mayúsculas, y cada uno colocado después y antes de
separadores, detrás de rellenos de distinto largo y en medio de textos
normales. Esto último importa: una función que corta el texto en un punto, o
que solo mira el principio, pasa una batería de ataques sueltos y cae con
uno compuesto. Cada ataque base va además en las codificaciones que PHP sabe
deshacer (de URL, entidades, `\u003c`, `\x3c`, base64 y otras): una función
que primero escapa y después decodifica solo cae con un ataque codificado.

### El oráculo

Para cada lugar hay una plantilla de HTML. El oráculo mete la salida de la
función en la plantilla, la analiza como lo haría un navegador y compara el
esqueleto del documento con el que deja un texto inofensivo. Si aparecen
etiquetas o atributos nuevos, o el texto se sale de su script, la salida
rompió el lugar. No busca palabras sospechosas: mira la estructura.

Como la salida de la función no depende del lugar, cada función se revisa
en los nueve lugares con una sola ejecución.

### Cuándo se silencia una alarma

Una regla silencia la función en todo el proyecto, no solo donde se probó.
Por eso el listón para escribirla es más alto que «resistió donde se usa»:

1. Resiste en todos los lugares donde el proyecto la usa hoy.
2. Resiste además en cuerpo, atributo entre comillas dobles y atributo entre
   comillas simples, se use ahí o no. Es lo mismo que el analizador da por
   hecho de `htmlspecialchars` con `ENT_QUOTES`.
3. Ninguno de sus usos está en un lugar desconocido. Si alguno lo está, no se
   concluye nada, aunque resista en los nueve lugares: ese punto puede ser uno
   que ninguna prueba cubre, como el comienzo de un `href`.
4. Después de la segunda pasada se revisa cada alarma que dejó de salir.
   Para el lugar de cada una se vuelve a pasar el analizador solo con las
   reglas de las funciones que resisten ahí; en un lugar desconocido no
   resiste ninguna. Si la alarma reaparece, la había silenciado una función
   que no debía. Para saber cuál, se añaden las demás reglas de una en una:
   se retiran las que por sí solas la vuelven a callar, y la revisión se
   repite. Si ninguna la calla sola, sino varias juntas, se retiran todas las
   que no resisten en ese lugar. Esto cubre también las funciones que se
   llaman dentro de otras, que el analizador no lista por separado.

Una función que resiste donde se usa pero no llega al listón aparece en el
informe como tal, y sus alarmas se mantienen.

Sin modelo no se escribe ninguna regla. Sin algo que diga que la función
fue escrita para limpiar, que una función cualquiera no deje pasar ataques
no significa nada: una que devuelve siempre lo mismo tampoco los deja pasar.

### Defensas usadas donde no sirven

Un analizador que da por buena una función calla en cada punto que la usa. Pero
`htmlspecialchars` no protege una cadena dentro de un `onclick`: el navegador
convierte `&#039;` en una comilla antes de leer el código. La batería ya dice en
qué lugares se rompe cada defensa, así que Crisol recorre el proyecto, busca
los puntos que escriben tal cual lo que ella devuelve y lista los que están en
uno de esos lugares, con el ataque que pasa y qué escribir ahí.

Son puntos para revisar. Está comprobado que la función se rompe en ese lugar;
no se sabe si un visitante controla el dato que llega. No se cuentan las
funciones que el proyecto declara más de una vez, porque no se sabe a cuál se
llama, ni los puntos cuyo lugar es desconocido. Las llamadas a un método desde
un objeto, como `$this->text->e($x)`, se siguen cuando una sola clase del
proyecto tiene un método con ese nombre.

### El arreglo

Para una función rota, el modelo recibe el código, el lugar y la entrada que
la rompió, y devuelve la función corregida. El arreglo pasa por el mismo
banco y el mismo oráculo. Si falla, el modelo recibe la entrada con la que
falló y lo intenta otra vez, un número fijo de rondas.

También se pide un arreglo para la defensa que no se rompe donde se usa hoy pero
no cumple del todo aquello para lo que fue escrita: quien la use mañana en un
atributo entre comillas simples confiará en ella. El arreglo tiene que resistir
en los lugares de uso y en los tres básicos de una página: el cuerpo y los
atributos entre comillas dobles y simples. A una función hecha para JavaScript
solo se le piden los suyos.

Un arreglo que resiste puede cambiar lo que ven los usuarios. Crisol
compara la función original y la corregida sobre 220 textos normales
(nombres, direcciones, precios, frases con tildes y signos) y lista los
que se verían distinto en la página. Si hay alguno, se los muestra al modelo y
le pide otro arreglo que no los toque. Al final se queda con el que menos
cambia, y descarta el que cambia más de la mitad, porque ya es otra función.
El arreglo nunca se aplica solo: es una propuesta para que una persona la
revise.

### Los hechos

Cada resultado queda guardado como un hecho: función, archivo y líneas,
huella del código, parámetro, cómo se la llamó, veredicto en cada lugar y
fecha. Si el código de la función cambia, la huella deja de coincidir y el
hecho ya no vale. Las reglas se generan de los hechos en cada ejecución.

## Lo que el resultado significa

- **Resiste** quiere decir: ninguna de las 24 431 entradas rompió esos
  lugares. No es una demostración para toda entrada posible.
- **Rota** quiere decir: hay una entrada concreta, que está en el informe,
  con la que la salida rompe el lugar. Eso se puede comprobar a mano.
- **Sin probar** quiere decir exactamente eso. No se concluye nada y las
  alarmas se mantienen.

## Límites conocidos

- Solo se trabajan las alarmas de inyección en páginas (XSS). Cualquier
  función escrita para limpiar datos se prueba ahí, también una pensada
  para SQL o para nombres de archivo, porque ahí está la alarma. Las
  alarmas de SQL, comandos y rutas todavía no tienen banco.
- Un método se ejecuta solo, en una clase vacía con su nombre a la que se
  añaden los otros métodos que llama. Los que leen una propiedad, una
  constante de clase o algo de la clase padre quedan sin probar.
- Un método que necesita un objeto nunca silencia alarmas, aunque resista:
  otra clase puede reemplazarlo.
- Las funciones que leen la configuración o la petición quedan sin probar,
  aunque el valor leído no cambie lo que hacen con el dato.
- Leer una posición que no existe de una lista, como la segunda parte de un
  texto que no tiene separador, cuenta como pieza que falta, aunque en el
  programa también faltaría. Esas funciones quedan sin probar.
- Lo que falta se reconoce por el error de PHP. Si la función atrapa ella
  misma el error de una función o una clase que no está, la prueba no se
  entera.
- Lo que el script hace después con el valor no se mira. Si lo pasa a `eval` o
  a `innerHTML`, puede ser peligroso aunque el lugar resista.
- El lugar es la posición en el HTML, no el significado del atributo. Una
  función que escapa bien no impide un `javascript:` dentro de un `href`.
- La función se prueba con los demás argumentos que propone el modelo. Una
  llamada con otros argumentos podría comportarse distinto.
- Las reglas valen para el código que se analizó. Hay que volver a ejecutar
  Crisol cuando el proyecto cambia; está pensado para correr en cada cambio.
