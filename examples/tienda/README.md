# Ejemplo: una tienda

Una tienda pequeña con funciones de limpieza propias (`lib.php` y
`Texto.php`) y una página, `buscar.php`, que escribe datos de la petición
a través de ellas. sink-php da ocho alarmas sobre esa página.

Cada función está para mostrar un caso distinto:

- `esc`: un escapador hecho a mano que resiste. Sus alarmas dejan de salir.
- `limpiar`: quita `<` y `>`. Sirve en el cuerpo de la página y se rompe
  dentro de un atributo entre comillas simples.
- `etiqueta`: el dato entra por el segundo parámetro, y la función llama a
  otras dos del proyecto (`esc` y `sin_control`), que hay que cargar para
  poder ejecutarla.
- `Texto::nombreArchivo`: un método estático que solo deja pasar una lista
  de caracteres. Resiste en todos los lugares, también en un atributo sin
  comillas, donde `htmlspecialchars` no alcanzaría.
- `Texto::atributo`: escapa las comillas dobles y no las simples. Resiste
  donde se usa hoy, pero no se le escribe regla: una regla la silenciaría
  también donde no resiste.
- `extension`: devuelve la extensión de un archivo. No es una defensa.

Para ejecutarlo, desde la raíz del repositorio:

```bash
bin/crisol check -sink-php /ruta/a/sink-php -repair examples/tienda
```

[informe.md](informe.md) es el informe de una ejecución.
