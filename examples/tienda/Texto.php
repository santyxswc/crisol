<?php
// Utilidades de texto de la tienda, como métodos estáticos.

class Texto
{
    /** Deja un texto listo para el valor de un atributo. */
    public static function atributo($valor)
    {
        return str_replace(
            array('&', '"', '<', '>'),
            array('&amp;', '&quot;', '&lt;', '&gt;'),
            self::recortar($valor)
        );
    }

    /** Quita los espacios de los extremos y limita el largo. */
    public static function recortar($valor)
    {
        return substr(trim((string) $valor), 0, 80);
    }

    /** Nombre de archivo: solo letras, números, punto, guion y guion bajo. */
    public static function nombreArchivo($nombre)
    {
        $permitidas = 'abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-';
        $limpio = '';
        foreach (str_split((string) $nombre) as $letra) {
            if (strpos($permitidas, $letra) !== false) {
                $limpio .= $letra;
            }
        }
        return $limpio;
    }
}
