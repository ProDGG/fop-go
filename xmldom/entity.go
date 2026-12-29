package xmldom

import (
	"bytes"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

var (
	entityDecl = regexp.MustCompile(`(?s)<!ENTITY\s+([^\s%"'<>&;]+)\s+(?:"([^"]*)"|'([^']*)')\s*>`)
	entityRef  = regexp.MustCompile(`&(#x[0-9A-Fa-f]+|#[0-9]+|[^\s&;#]+);`)
	dtdComment = regexp.MustCompile(`(?s)<!--.*?-->`)
)

const (
	maxEntityDepth = 16
	maxEntityText  = 16 << 20 // text all entity references of a document may expand to
)

// doctypeEntities returns the general entities declared in the internal subset
// of a DOCTYPE, fully expanded. data is the document, used to bound the size
// of the expansion ("billion laughs").
func doctypeEntities(doctype string, data []byte) (map[string]string, error) {
	if !strings.HasPrefix(doctype, "DOCTYPE") || !strings.Contains(doctype, "<!ENTITY") {
		return nil, nil
	}
	raw := map[string]string{}
	for _, m := range entityDecl.FindAllStringSubmatch(dtdComment.ReplaceAllString(doctype, ""), -1) {
		if _, dup := raw[m[1]]; !dup { // the first declaration is binding
			raw[m[1]] = m[2] + m[3]
		}
	}
	size := 0
	var expand func(s string, depth int) (string, error)
	expand = func(s string, depth int) (string, error) {
		if depth > maxEntityDepth {
			return "", fmt.Errorf("entities are nested too deeply or recursive")
		}
		var sb strings.Builder
		pos := 0
		for _, ix := range entityRef.FindAllStringSubmatchIndex(s, -1) {
			sb.WriteString(s[pos:ix[0]])
			pos = ix[1]
			name := s[ix[2]:ix[3]]
			if name[0] == '#' {
				digits, base := name[1:], 10
				if digits[0] == 'x' {
					digits, base = digits[1:], 16
				}
				n, err := strconv.ParseUint(digits, base, 32)
				if err != nil || !utf8.ValidRune(rune(n)) {
					return "", fmt.Errorf("invalid character reference &%s;", name)
				}
				sb.WriteRune(rune(n))
				continue
			}
			v, ok := raw[name]
			if !ok {
				sb.WriteString(s[ix[0]:ix[1]]) // predefined or HTML entity, resolved below
				continue
			}
			e, err := expand(v, depth+1)
			if err != nil {
				return "", err
			}
			sb.WriteString(e)
			if size += len(e); size > maxEntityText {
				return "", fmt.Errorf("entities expand to too much text")
			}
		}
		sb.WriteString(s[pos:])
		return sb.String(), nil
	}
	out := make(map[string]string, len(raw))
	total := 0
	for name, v := range raw {
		if strings.Contains(v, "<") {
			continue // markup in entities is not supported; a reference reports the entity as unknown
		}
		e, err := expand(v, 0)
		if err != nil {
			return nil, err
		}
		e = predefined.Replace(e)
		if total += len(e) * bytes.Count(data, []byte("&"+name+";")); total > maxEntityText {
			return nil, fmt.Errorf("entities expand to too much text")
		}
		out[name] = e
	}
	return out, nil
}

var predefined = strings.NewReplacer("&lt;", "<", "&gt;", ">", "&quot;", `"`, "&apos;", "'", "&nbsp;", "\u00a0", "&amp;", "&")

// decodeUTF16 converts a UTF-16 document (with a byte order mark, or starting
// with "<") to UTF-8; other input is returned unchanged.
func decodeUTF16(b []byte) []byte {
	if len(b) < 4 {
		return b
	}
	var be bool
	switch {
	case b[0] == 0xFF && b[1] == 0xFE:
		b = b[2:]
	case b[0] == 0xFE && b[1] == 0xFF:
		b, be = b[2:], true
	case b[0] == '<' && b[1] == 0 && b[3] == 0:
	case b[0] == 0 && b[1] == '<' && b[2] == 0:
		be = true
	default:
		return b
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		if be {
			u[i] = uint16(b[2*i])<<8 | uint16(b[2*i+1])
		} else {
			u[i] = uint16(b[2*i+1])<<8 | uint16(b[2*i])
		}
	}
	return []byte(string(utf16.Decode(u)))
}
