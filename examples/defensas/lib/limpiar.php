<?php
/*
 * @file lib/limpiar.php
 * @brief Funciones que ajustan un valor antes de escribirlo en la página.
 * @author Santiago Caicedo
 */

/** Devuelve el texto con los caracteres ya convertidos a letras normales. */
function deshacer_escapes($texto)
{
    $escapado = htmlspecialchars((string) $texto, ENT_QUOTES, 'UTF-8');
    return html_entity_decode($escapado, ENT_QUOTES, 'UTF-8');
}

/** Pone las comillas en su forma simple para comparar el valor. */
function normalizar_comillas($texto)
{
    $escapado = htmlspecialchars((string) $texto, ENT_QUOTES, 'UTF-8');
    return str_replace(
        array('&#039;', '&quot;'),
        array("'", '"'),
        $escapado
    );
}

/** Decodifica el valor escapado para guardarlo en su forma original. */
function decodificar_valor($texto)
{
    return urldecode(htmlspecialchars((string) $texto, ENT_QUOTES, 'UTF-8'));
}

/** Prepara el valor del parámetro para escribirlo en el atributo. */
function valor_parametro($texto)
{
    return addslashes((string) $texto);
}

/** Número de sección: si el valor no es un número, queda en cero. */
function numero_seccion($texto)
{
    return (string) (int) $texto;
}

/** Importe con dos decimales para mostrar en la ficha. */
function total_importe($texto)
{
    return number_format((float) $texto, 2, '.', '');
}
