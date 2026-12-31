<?php
require __DIR__ . '/lib.php';
require __DIR__ . '/Texto.php';
$termino = limpiar($_GET['q'] ?? '');
$ciudad = esc($_GET['ciudad'] ?? '');
?>
<!doctype html>
<html lang="es">
<head><title>Buscar</title></head>
<body>
<h1>Resultados para <?php echo $termino; ?></h1>
<form action="buscar.php">
    <input type='text' name='q' value='<?php echo $termino; ?>'>
    <input type="text" name="ciudad" value="<?php echo $ciudad; ?>">
</form>
<p>Entregas en <?php echo $ciudad; ?></p>
<p><?php echo etiqueta('Cliente', $_GET['cliente'] ?? ''); ?></p>
<p>Nota: <input type="text" name="nota" value="<?php echo Texto::atributo($_GET['nota'] ?? ''); ?>"></p>
<p><a class=archivo-<?php echo Texto::nombreArchivo($_GET['archivo'] ?? ''); ?> href="descargas.php">Descargar</a></p>
<p>Tipo de archivo: <?php echo extension($_GET['archivo'] ?? ''); ?></p>
</body>
</html>
