<?php
// Funciones propias de una tienda pequeña: así "limpia" sus datos.

/** Escapa un texto para escribirlo en la página. */
function esc($texto)
{
    return str_replace(
        array('&', '<', '>', '"', "'"),
        array('&amp;', '&lt;', '&gt;', '&quot;', '&#039;'),
        (string) $texto
    );
}

/** Limpia lo que escribe el cliente antes de mostrarlo. */
function limpiar($valor)
{
    $valor = trim($valor);
    return str_replace(array('<', '>'), '', $valor);
}

/** Quita los caracteres de control de un texto. */
function sin_control($texto)
{
    return preg_replace('/[\x00-\x1F\x7F]/', '', (string) $texto);
}

/** Etiqueta de un campo: el prefijo es fijo y el nombre lo escribe el cliente. */
function etiqueta($prefijo, $nombre)
{
    return $prefijo . ': ' . esc(sin_control($nombre));
}

/** Extensión del archivo que sube el cliente. */
function extension($archivo)
{
    return substr(strrchr($archivo, '.'), 1);
}
