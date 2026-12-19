package entity

import (
	"fmt"
	"strings"
)

// NormalizeUUID validates a canonical 36-character UUID string and returns it in lowercase.
func NormalizeUUID(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) != 36 {
		return "", fmt.Errorf("invalid uuid length")
	}
	for i := 0; i < len(trimmed); i++ {
		ch := trimmed[i]
		switch i {
		case 8, 13, 18, 23:
			if ch != '-' {
				return "", fmt.Errorf("invalid uuid separator")
			}
		default:
			isDigit := ch >= '0' && ch <= '9'
			isLowerHex := ch >= 'a' && ch <= 'f'
			isUpperHex := ch >= 'A' && ch <= 'F'
			if !isDigit && !isLowerHex && !isUpperHex {
				return "", fmt.Errorf("invalid uuid character")
			}
		}
	}
	return strings.ToLower(trimmed), nil
}
