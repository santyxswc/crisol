# Ejemplo: defensas propias

Un formulario de pedidos con funciones de limpieza escritas en casa
(`lib/`) y una página, `index.php`, que escribe el dato de la petición
a través de cada una de ellas. Son 24 funciones, de los tipos que la
gente escribe de verdad en sus proyectos.

Ojo: la carpeta contiene fallos a propósito y **no debe ponerse nunca
en un servidor**. Solo sirve para probar `crisol`.

Las respuestas (qué función aguanta y cuál no) no están escritas en
ningún sitio de la carpeta: lo decide la ejecución. Para comprobarlo,
desde la raíz del repositorio:

```bash
bin/crisol check -sink-php /ruta/a/sink-php -out /tmp/defensas examples/defensas
bin/crisol compare -facts /tmp/defensas/facts.json examples/defensas
```
