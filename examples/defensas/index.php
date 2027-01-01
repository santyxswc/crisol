<?php
require __DIR__ . '/lib/escapar.php';
require __DIR__ . '/lib/filtrar.php';
require __DIR__ . '/lib/validar.php';
require __DIR__ . '/lib/limpiar.php';
?>
<!doctype html>
<html lang="es">
<head>
<meta charset="utf-8">
<title>Ficha de pedido</title>
</head>
<body>
<h1>Ficha del pedido</h1>

<p>Resumen: <?= texto_pagina($_GET['x'] ?? '') ?></p>
<p>Observaciones: <?= texto_plano($_GET['x'] ?? '') ?></p>
<p>Seccion: <?= numero_seccion($_GET['x'] ?? '') ?></p>
<p>Detalle: <?= quitar_script($_GET['x'] ?? '') ?></p>
<p>Comentario: <?= filtrar_etiquetas($_GET['x'] ?? '') ?></p>
<p>Nota: <?= preparar_texto($_GET['x'] ?? '') ?></p>
<p>Estado: <?= texto_simple($_GET['x'] ?? '') ?></p>
<p>Aviso: <?= deshacer_escapes($_GET['x'] ?? '') ?></p>

<form action="index.php">
    <input type="text" name="cliente" value="<?= escapar_html($_GET['x'] ?? '') ?>">
    <input type="text" name="resumen" value="<?= texto_corto($_GET['x'] ?? '') ?>" title="Resumen corto">
    <input type="text" name="usuario" data-usuario="<?= prefijo_usuario($_GET['x'] ?? '') ?>">
    <input type="text" name="importe" value="<?= total_importe($_GET['x'] ?? '') ?>">
    <input type="text" name="dato" value="<?= limpiar_atributo($_GET['x'] ?? '') ?>">
    <input type="text" name="valor" value="<?= decodificar_valor($_GET['x'] ?? '') ?>">
    <input type="text" name="parametro" value="<?= valor_parametro($_GET['x'] ?? '') ?>">
    <span class="item-<?= identificador_clase($_GET['x'] ?? '') ?>">Articulo</span>

    <input type='text' name='entidad' value='<?= convertir_entidades($_GET['x'] ?? '') ?>'>
    <input type='text' name='comilla' value='<?= reemplazar_caracteres($_GET['x'] ?? '') ?>'>
    <input type='text' name='codigo' data-codigo='<?= codigo_valido($_GET['x'] ?? '') ?>'>
    <input type='text' name='recurso' placeholder='<?= nombre_recurso($_GET['x'] ?? '') ?>'>
    <input type='text' name='espacios' value='<?= filtrar_espacios($_GET['x'] ?? '') ?>'>
    <input type='text' name='atributo' value='<?= atributo_texto($_GET['x'] ?? '') ?>'>
    <input type='text' name='marcas' value='<?= quitar_marcas($_GET['x'] ?? '') ?>'>
    <input type='text' name='normalizado' value='<?= normalizar_comillas($_GET['x'] ?? '') ?>'>
    <button type="button" onclick="avisar('<?= escapar_html($_GET['x'] ?? '') ?>')">Avisar</button>
</form>
<script>
var pedido = <?= escapar_html($_GET['x'] ?? '') ?>;
</script>
</body>
</html>
