<?php
/*
 * @file lib/validar.php
 * @brief Funciones que comprueban el formato de un valor antes de usarlo.
 * @author Santiago Caicedo
 */

/** Comprueba que el texto sean solo palabras simples. */
function texto_simple($texto)
{
    if (preg_match('/^[a-zA-Z]+$/m', (string) $texto)) {
        return $texto;
    }
    return '';
}

/** Código de pedido: letras, números y guion, o nada. */
function codigo_valido($texto)
{
    if (preg_match('/\A[a-z0-9-]+\z/i', (string) $texto)) {
        return $texto;
    }
    return '';
}

/** Deja del identificador solo los caracteres de una clase CSS. */
function identificador_clase($texto)
{
    return preg_replace('/[^A-z0-9_-]/', '', (string) $texto);
}

/** Prefijo de usuario: solo letras, números, guion y guion bajo. */
function prefijo_usuario($texto)
{
    return preg_replace('/[^a-zA-Z0-9_-]/', '', (string) $texto);
}

/** Nombre del recurso: letras, números, punto, guion y guion bajo. */
function nombre_recurso($texto)
{
    return preg_replace('/[^a-zA-Z0-9._-]/', '', (string) $texto);
}

/** Deja el texto solo con letras, números y espacios. */
function filtrar_espacios($texto)
{
    return preg_replace('/[^a-zA-Z0-9 ]/', '', (string) $texto);
}
