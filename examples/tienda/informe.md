# Informe de defensas — tienda

Generado: 2027-01-01 04:30:28

## Resumen

El analizador levantó 8 alarmas; tras aplicar las defensas que resisten quedan 4. 

Se pusieron a prueba 5 defensas con 24.431 ataques cada una: 2 cumplen, 2 cumplen a medias, 1 fue escrita para otra cosa. 2 tienen un arreglo propuesto que pasó los mismos ataques. Uno de esos arreglos no cambia lo que se ve de ningún texto normal.

En total se revisaron 6 funciones del proyecto: 4 resisten en los lugares donde se usan y 1 está rota en alguno. 1 función no fue escrita como defensa. Las 4 alarmas que dejaron de salir se revisaron una por una: la función por la que pasa cada una resiste en el lugar donde se escribe.

## Qué tan buenas son las defensas

| Función | Para qué fue escrita | Resultado | Ataque que la rompe | Lo que devolvió | Arreglo comprobado |
|---|---|---|---|---|---|
| esc (primer parámetro) | escrita para escapar HTML | cumple | — | — | no se intentó |
| limpiar (primer parámetro) | escrita para escapar HTML | cumple a medias | `"><svg onload=alert(1)>` | `"svg onload=alert(1)` | sí, cambia 14 textos normales |
| Texto::atributo (primer parámetro) | escrita para escapar HTML | cumple a medias | `'><svg onload=alert(1)>` | `'&gt;&lt;svg onload=alert(1)&gt;` | sí |
| Texto::nombreArchivo (primer parámetro) | escrita para nombres de archivo o rutas | otro propósito | — | — | no se intentó |
| etiqueta (segundo parámetro) | escrita para escapar HTML | cumple | — | — | no se intentó |

Que una función no cumpla su propósito no prueba que una página sea vulnerable: eso depende del lugar donde el proyecto escribe su resultado.

## Defensas rotas

Estas funciones no logran hacer inofensivas todas las entradas de prueba en al menos un lugar donde se usa su resultado.

### limpiar (escrita para escapar HTML) (lib.php:15-19)

- **Parámetro:** primer parámetro
- **Alarmas que pasan por ella:** 2

- **Lugar en la página:** cuerpo HTML
  - **Resultado:** resiste 24431 entradas
- **Lugar en la página:** atributo con comillas simples
  - **Resultado:** se rompe: de 24431 entradas, 921 la rompen
  - **Entrada que la rompe:** `'><svg onload=alert(1)>`
  - **Lo que devuelve:** `'svg onload=alert(1)`

En lugares donde el proyecto no la usa hoy también se rompería: atributo con comillas dobles, atributo sin comillas, cadena JS con comillas dobles en <script>, cadena JS con comillas simples en <script>, manejador de eventos con comillas dobles, manejador de eventos con comillas simples, valor completo en <script>.

**Arreglo propuesto:**

```php
function limpiar($valor)
{
    $valor = trim($valor);
    return htmlspecialchars($valor, ENT_QUOTES | ENT_HTML5, 'UTF-8');
}
```

*Aceptado en ronda 1.*

**Entradas legítimas cuyo resultado se ve diferente con el arreglo:**

- Se veía `5  6`, se verá `5 < 6`
- Se veía `6  5`, se verá `6 > 5`
- Se veía `a  b  c`, se verá `a < b > c`
- Se veía `12`, se verá `1<2`
- Se veía `xy`, se verá `x<y`
- Se veía `abc`, se verá `a<b>c`
- Se veía `Fish & Chips`, se verá `Fish &amp; Chips`
- Se veía `© 2026`, se verá `&copy; 2026`
- Se veía ``, se verá `<`
- Se veía ``, se verá `>`
- Se veía `Use br for a line break`, se verá `Use <br> for a line break`
- Se veía `I 3 PHP`, se verá `I <3 PHP`
- Se veía `if (a  b && c  d)`, se verá `if (a < b && c > d)`
- Se veía `3`, se verá `<3`

21 entradas legítimas se escriben distinto pero se ven igual.

## Arreglos para reforzar otras defensas

No está comprobado que estas funciones se rompan donde el proyecto las usa hoy, pero no cumplen del todo aquello para lo que fueron escritas. Cada arreglo pasó los mismos ataques que la función original.

### Texto::atributo (escrita para escapar HTML) (Texto.php:7-14)

Se rompe en este lugar: atributo con comillas simples. Con `'><svg onload=alert(1)>` devuelve `'&gt;&lt;svg onload=alert(1)&gt;`.

**Arreglo propuesto:**

```php
public static function atributo($valor)
{
    return str_replace(
        array('&', '"', "'", '<', '>'),
        array('&amp;', '&quot;', '&#039;', '&lt;', '&gt;'),
        self::recortar($valor)
    );
}
```

*Aceptado en ronda 1.*

11 entradas legítimas se escriben distinto pero se ven igual.

## Defensas que resisten

Estas funciones hacen inofensivas todas las entradas de prueba en todos los lugares conocidos donde se usa su resultado.

| Función | Archivo | Líneas | Parámetro | Lugares | Entradas probadas | Alarmas | Silenciadas |
|---------|---------|--------|-----------|---------|-------------------|---------|------------|
| esc (escrita para escapar HTML) | lib.php | 5-12 | primer parámetro | cuerpo HTML, atributo con comillas dobles | 24431 | 2 | sí |
| Texto::atributo (escrita para escapar HTML) | Texto.php | 7-14 | primer parámetro | atributo con comillas dobles | 24431 | 1 | no |
| Texto::nombreArchivo (escrita para nombres de archivo o rutas) | Texto.php | 23-33 | primer parámetro | atributo sin comillas | 24431 | 1 | sí |
| etiqueta (escrita para escapar HTML) | lib.php | 28-31 | segundo parámetro | cuerpo HTML | 24431 | 1 | sí |

`Texto::atributo` resiste donde se usa hoy, pero no en atributo con comillas simples. Una regla la silenciaría en todo el proyecto, así que no se escribe y sus alarmas se mantienen.

## Funciones que no son defensas

Un modelo de lenguaje juzgó que estas funciones no fueron escritas para limpiar datos; no se concluye nada sobre ellas y sus alarmas permanecen.

### extension (no es una defensa) (lib.php:34-37)

- **Parámetro:** primer parámetro
- **Razón del modelo:** "The function extracts the substring after the last dot from a filename, which is cutting a part out of a name rather than defending against injection."

---

> **Nota:** Una defensa que resiste lo hizo frente a estas entradas de prueba en estos lugares; no significa que resista cualquier entrada. Un arreglo propuesto es una sugerencia que una persona debe revisar y aplicar; que pase las pruebas no garantiza que sea correcto para todos los casos reales.
