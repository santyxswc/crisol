# Crisol

Crisol pone a prueba las funciones de limpieza que una aplicación PHP
escribió por su cuenta. Las ejecuta contra miles de entradas de ataque y
dice cuáles resisten, cuáles se rompen y con qué entrada exacta. Para las
rotas propone un arreglo y lo somete a la misma prueba antes de mostrarlo.
Cada ejecución deja además `informe.html`, una página para compartir con personas que no programan.

Está en desarrollo para la Huawei ICT Competition 2026–2027, categoría
Innovación. Trabaja sobre [sink-php](https://github.com/santyxswc/sink-php),
un analizador de flujo de datos para PHP.

## Por qué

Casi toda aplicación PHP con algunos años tiene funciones propias como
`limpiar()`, `esc()` o `Html::cleanId()`. Un analizador no sabe si
funcionan: o confía en ellas y deja pasar las que están mal hechas, o no
confía y llena el reporte de alarmas falsas. Quien mantiene la aplicación
termina revisando cientos de avisos a mano, o dejando de leerlos.

Una función de limpieza se puede ejecutar. Crisol hace eso en vez de
opinar: si una entrada rompe la función, la muestra; si ninguna de las
24 431 la rompe, lo dice y retira las alarmas que dependían de ella.

## Cómo funciona

1. sink-php analiza el proyecto y lista las funciones propias por las que
   pasó el dato de cada alarma, y por cuál parámetro.
2. Crisol mira dónde escribe el proyecto el resultado de cada una: cuerpo
   de la página, atributo entre comillas, texto de un script.
3. Un modelo de lenguaje lee la función y dice para qué fue escrita y cómo
   se la llama. No decide si funciona.
4. La función real se ejecuta en un contenedor sin red contra la batería
   de ataques, y un oráculo revisa si alguna salida se sale de su lugar.
5. Si resiste, Crisol escribe una regla para sink-php y sus alarmas dejan
   de salir. Si se rompe, el modelo propone un arreglo, que pasa por la
   misma prueba, y se listan los textos normales que cambiarían.
6. Crisol busca además los puntos del proyecto que confían en una defensa en
   un lugar donde no sirve, como `htmlspecialchars` dentro de un `onclick`. El
   analizador no avisa de ellos.
7. El resultado es un informe en español, para quien mantiene la aplicación.

El modelo propone y la ejecución decide. El modelo nunca descarta una
alarma y ningún arreglo se aplica solo. El detalle está en
[docs/diseno.md](docs/diseno.md).

## Ejemplo

[examples/tienda](examples/tienda) es una tienda pequeña con ocho alarmas
de sink-php. Esto es lo que Crisol dice de ella:

```
Proyecto: tienda
El analizador levantó 8 alarmas; tras aplicar las defensas que resisten quedan 4.
Se revisaron 6 funciones: 4 resisten donde se usan y 1 está rota.
1 función no fue escrita como defensa.
Todas las funciones se pudieron probar.
4 alarmas silenciadas, cada una revisada en su lugar.
Defensas puestas a prueba: 5 (cumplen 2, a medias 2, no cumplen 0, escritas para otra cosa 1); con arreglo comprobado: 2 (1 sin cambiar ningún texto normal).
```

| Función | Qué encontró Crisol |
|---|---|
| `esc` | Resiste 24 431 entradas en el cuerpo y en atributos entre comillas. Sus dos alarmas dejan de salir. |
| `etiqueta` | El dato entra por el segundo parámetro y pasa por otras dos funciones del proyecto. Resiste. |
| `Texto::nombreArchivo` | Método estático que solo deja pasar letras, números, punto y guiones. Resiste en los nueve lugares, incluido un atributo sin comillas. |
| `Texto::atributo` | Resiste donde se usa hoy, pero no entre comillas simples. No se escribe regla y su alarma se mantiene. Se propone un arreglo para que también resista ahí. |
| `limpiar` | Rota: `'><svg onload=alert(1)>` se sale de un atributo entre comillas simples. Se propone un arreglo que pasó la misma batería, con la lista de textos normales que cambiarían. |
| `extension` | No es una defensa. No se concluye nada y su alarma se mantiene. |

El informe completo de esa ejecución está en
[examples/tienda/informe.md](examples/tienda/informe.md).

## Resultados

Medido el 1 de enero de 2027 en 17 aplicaciones PHP de código abierto, hasta 300
funciones de cada una, con modelos abiertos. Cada «no cumple» se leyó a mano. Los
nombres no se publican: una defensa floja no prueba que una página sea vulnerable.

| | |
|---|---|
| Defensas propias para una página puestas a prueba | 76 |
| Cumplen | 43 |
| Cumplen a medias: sirven en un lugar y se rompen en otro básico | 29 |
| No cumplen | 4, de las que 2 lo son de verdad y 2 estaban mal clasificadas |
| Con un arreglo que pasó los mismos 24 431 ataques | 32 de las 33 que fallan |
| Alarmas del analizador silenciadas | ninguna |

¿Basta con preguntarle al modelo? En 16 aplicaciones se le preguntó por 125
funciones sin ejecutarlas, lugar por lugar. En 28 dijo que al menos un lugar era
seguro y un ataque lo rompía. En el cuerpo y en los atributos entre comillas casi
no se equivoca (2 veces en 375 respuestas); falla sobre todo dentro de
JavaScript y en los atributos sin comillas.

## Uso

Hace falta Go 1.27, Docker y sink-php compilado desde su rama `main`: el
formato `candidates` y las reglas con `declared: true` que Crisol usa
todavía no están en una versión publicada.

```bash
go build -o bin/crisol ./cmd/crisol

export CRISOL_LLM_BASE_URL=https://…/v1     # cualquier servicio compatible con la API de OpenAI
export CRISOL_LLM_MODEL=nombre-del-modelo
export CRISOL_LLM_API_KEY=…

bin/crisol check -sink-php /ruta/a/sink-php -repair examples/tienda
```

Opciones de `crisol check`:

| Opción | Qué hace |
|---|---|
| `-sink-php` | Ruta del binario de sink-php. |
| `-image` | Imagen de PHP para el banco de pruebas (por defecto `php:8.2-cli`). |
| `-out` | Carpeta de resultados (por defecto `.crisol`). |
| `-repair` | Propone arreglos para las defensas que se rompen donde se usan o que no cumplen del todo su propósito. |
| `-rounds` | Intentos de arreglo por función (por defecto 3). |
| `-jobs` | Funciones que se prueban a la vez (por defecto 4). Cada una usa un contenedor de 512 MB. El resultado no depende de este número. |
| `-max` | Límite de funciones a probar. Con `-all` se reparte entre las que tienen alarmas y las demás, empezando por las que más se usan. |
| `-all` | También prueba las funciones del proyecto que parecen defensas aunque ninguna alarma pase por ellas. De ellas no se concluye nada sobre las páginas y no se escribe ninguna regla. |
| `-fragments-in-body` | Supone que los archivos que no empiezan la página se incluyen en el texto de la página, y que ahí se llama a las funciones que escriben. Sin ella, el lugar de esas salidas es desconocido. |
| `-no-model` | Ejecuta sin modelo: prueba y reporta, pero no silencia nada. |

### Página web

`crisol serve` abre una página para quien no usa la terminal: se sube el
proyecto en un `.zip` y, al terminar, se ven las cifras, el informe y los
parches.

```bash
bin/crisol serve -sink-php /ruta/a/sink-php
```

![Resultado de un análisis en la página web](docs/img/pagina.png)

| Opción | Qué hace |
|---|---|
| `-addr` | Dirección donde escucha (por defecto `127.0.0.1:8080`, solo este equipo). La página no pide contraseña; con otra dirección, cualquiera que llegue a ella puede usarla, y Crisol lo advierte. |
| `-work` | Carpeta de trabajo (por defecto `.crisol-web`). Los informes quedan en `results/`. |
| Las demás | Las de `check`. Aquí `-all` y `-repair` vienen activadas y `-max` es 60. |

Los análisis se hacen de a uno; hasta diez esperan en fila. Del `.zip` (50 MB
como máximo) solo se extraen los archivos PHP y de plantillas, y se rechaza
completo si trae rutas que salen de su carpeta, enlaces o nombres repetidos. El
código se borra al terminar, también si el análisis falla. El informe se queda y
cita partes del código. El código de las funciones que se prueban se envía al
modelo configurado, igual que en `check`.

`crisol places` no prueba nada: dice en qué lugares de la página escriben las
alarmas de XSS y, cuando el lugar es desconocido, por qué. Sirve para saber
antes de una ejecución cuánto se podrá concluir.

```bash
bin/crisol places -sink-php /ruta/a/sink-php examples/tienda
```

| Opción | Qué hace |
|---|---|
| `-sink-php` | Ruta del binario de sink-php. |
| `-fragments-in-body` | La misma suposición que en `check`. |
| `-list` | Con un motivo de la tabla, como `nested`, lista `archivo:línea:columna` de sus puntos. |

`crisol compare` tampoco prueba nada: pregunta al modelo, función por
función, si su resultado es seguro en cada lugar, y compara sus respuestas con
lo que la ejecución ya comprobó. Cuenta acuerdos, falsos seguros (el modelo
dijo seguro y un ataque rompió) y falsas alarmas. Entran todas las funciones
probadas, también las que ninguna alarma nombra (`check -all`).

```bash
bin/crisol compare -facts .crisol/facts.json examples/tienda
```

| Opción | Qué hace |
|---|---|
| `-facts` | Ruta del archivo `facts.json` que produjo `check` (obligatorio). |
| `-out` | Directorio de salida; por omisión el del archivo de facts. |
| `-jobs` | Cuántas preguntas se hacen a la vez (por omisión 4). |
| `-cache` | Directorio donde se guardan las respuestas del modelo; en una segunda ejecución sobre el mismo código se reutilizan sin llamar al modelo. Con `-offline` no hace falta red ni clave, solo `CRISOL_LLM_MODEL`. |

En la carpeta de resultados de `check` quedan `informe.md`, `facts.json` (lo
comprobado, con la huella del código de cada función), `audited.json` (lo mismo
de las funciones que ninguna alarma nombra, de las que no sale ninguna regla),
`rules/crisol.yaml`
(las reglas para sink-php) y `crisol.log`. Con `-repair`, en `parches/` quedan
parches propuestos: pasaron las mismas pruebas que la función rota, pero son
solo propuestas, que una persona revisa y aplica con `git apply`; Crisol nunca
cambia el proyecto.

El código de salida es 0 si no hay defensas rotas, 1 si las hay y 2 si
hubo un error.

## Qué garantiza y qué no

- «Resiste» significa que ninguna entrada de la batería rompió los lugares
  probados. No es una demostración para toda entrada.
- «Rota» viene siempre con la entrada que la rompe, para comprobarlo a mano.
- Lo que no se pudo probar se dice, y sus alarmas se mantienen.
- El código del proyecto se ejecuta aislado: sin red, sin privilegios, con
  el sistema de archivos de solo lectura y recursos limitados.

Los límites actuales están en [docs/diseno.md](docs/diseno.md#límites-conocidos).

## Licencia

Apache-2.0. Ver [LICENSE](LICENSE).
