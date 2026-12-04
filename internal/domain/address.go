package domain

import (
	"strings"
	"unicode"
)

func NormalizeAddress(address string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		switch upper := unicode.ToUpper(r); upper {
		case '‐', '‑', '‒', '–', '—', '―', '−', '﹣', '－':
			return '-'
		case 'А':
			return 'A'
		case 'В':
			return 'B'
		case 'С':
			return 'C'
		case 'Е':
			return 'E'
		case 'Н':
			return 'H'
		case 'К':
			return 'K'
		case 'М':
			return 'M'
		case 'О':
			return 'O'
		case 'Р':
			return 'P'
		case 'Т':
			return 'T'
		case 'Х':
			return 'X'
		case 'У':
			return 'Y'
		default:
			return upper
		}
	}, address)
}
