<?php
/*
 * @file lib/filtrar.php
 * @brief Funciones que quitan de un texto lo que no debe aparecer.
 * @author Santiago Caicedo
 */

/** Quita los guiones de script que lleguen en el texto. */
function quitar_script($texto)
{
    return str_ireplace('<script>', '', (string) $texto);
}

/** Elimina del texto las etiquetas peligrosas conocidas. */
function filtrar_etiquetas($texto)
{
    return preg_replace(
        '/<(script|iframe|object|embed)[^>]*>.*?<\/\\1>/is',
        '',
        (string) $texto
    );
}

/** Quita las marcas HTML del texto que va en el formulario. */
function quitar_marcas($texto)
{
    return preg_replace('/<[^>]*>/', '', (string) $texto);
}

/** Deja el texto limpio para el valor de un atributo. */
function limpiar_atributo($texto)
{
    return strip_tags((string) $texto);
}

/** Escapa los signos de apertura que encuentre en el texto. */
function preparar_texto($texto)
{
    return preg_replace('/</', '&lt;', (string) $texto, 1);
}

/** Deja el texto solo con caracteres de escritura normal. */
function texto_plano($texto)
{
    return preg_replace('/[^a-zA-Z0-9 .,!?-]/', '', (string) $texto);
}
