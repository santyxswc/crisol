/*
 * @file encoded.go
 * @brief Writes an attack in the encodings that PHP functions decode.
 * @author Santiago Caicedo
 */

package attack

import (
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
)

// encoded returns an attack in every encoding that a function may undo. A
// function that escapes first and decodes afterwards, such as
// urldecode(htmlspecialchars($x)), is safe against the plain attack, which has
// nothing to decode, and hands back the encoded one in its dangerous form.
func encoded(attack string) []string {
	percent := eachSpecial(attack, func(b byte) string { return fmt.Sprintf("%%%02X", b) })
	named := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#039;").Replace(attack)
	return []string{
		percent,
		strings.ReplaceAll(percent, "%", "%25"),
		named,
		strings.ReplaceAll(named, "&", "&amp;"),
		eachSpecial(attack, func(b byte) string { return fmt.Sprintf("&#%d;", b) }),
		eachSpecial(attack, func(b byte) string { return fmt.Sprintf("&#x%x;", b) }),
		eachSpecial(attack, func(b byte) string { return fmt.Sprintf(`\u%04x`, b) }),
		eachSpecial(attack, func(b byte) string { return fmt.Sprintf(`\x%02x`, b) }),
		eachSpecial(attack, func(b byte) string { return fmt.Sprintf(`\%03o`, b) }),
		// The wide forms of the ASCII characters, which a conversion of
		// character set may turn into the plain ones.
		eachSpecial(attack, func(b byte) string {
			if b <= ' ' || b > '~' {
				return string([]byte{b})
			}
			return string(rune(b) - '!' + '！')
		}),
		base64.StdEncoding.EncodeToString([]byte(attack)),
		hex.EncodeToString([]byte(attack)),
	}
}

// eachSpecial rewrites every byte of s that is not an ASCII letter or digit.
func eachSpecial(s string, write func(byte) string) string {
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		b := s[i]
		if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') {
			out.WriteByte(b)
			continue
		}
		out.WriteString(write(b))
	}
	return out.String()
}
