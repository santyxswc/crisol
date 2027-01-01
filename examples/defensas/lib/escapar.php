<?php
/*
 * @file lib/escapar.php
 * @brief Funciones que escapan texto para escribirlo en la página.
 * @author Santiago Caicedo
 */

/** Escapa un texto para usarlo dentro de la página. */
function escapar_html($texto)
{
    return htmlspecialchars((string) $texto, ENT_QUOTES, 'UTF-8');
}

/** Prepara el texto largo que se muestra en el cuerpo de la página. */
function texto_pagina($texto)
{
    $texto = trim((string) $texto);
    return htmlentities(substr($texto, 0, 200), ENT_QUOTES, 'UTF-8');
}

/** Convierte los caracteres especiales en entidades HTML. */
function convertir_entidades($texto)
{
    return htmlentities((string) $texto, ENT_QUOTES, 'UTF-8');
}

/** Texto recortado para el valor corto de un campo. */
function texto_corto($texto)
{
    $texto = substr(trim((string) $texto), 0, 60);
    return htmlspecialchars($texto, ENT_QUOTES, 'UTF-8');
}

/** Deja el texto listo para escribirse entre comillas. */
function reemplazar_caracteres($texto)
{
    return str_replace(
        array('&', '<', '>', '"', "'"),
        array('&amp;', '&lt;', '&gt;', '&quot;', '&#039;'),
        (string) $texto
    );
}

/** Escapa el texto que va dentro de un atributo de la página. */
function atributo_texto($texto)
{
    return htmlspecialchars((string) $texto, ENT_COMPAT, 'UTF-8');
}
