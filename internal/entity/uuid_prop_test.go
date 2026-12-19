package entity

import (
	"fmt"
	"strings"
	"testing"
	"testing/quick"
)

func formatUUIDFromBytes(raw [16]byte) string {
	return fmt.Sprintf(
		"%08x-%04x-%04x-%04x-%012x",
		raw[0:4],
		raw[4:6],
		raw[6:8],
		raw[8:10],
		raw[10:16],
	)
}

func TestPropertyNormalizeUUIDCanonicalizesValidAndRejectsInvalid(t *testing.T) {
	prop := func(raw [16]byte, upperMask uint32, leadSpaces, tailSpaces, mutationKind uint8) bool {
		canonical := formatUUIDFromBytes(raw)
		var b strings.Builder
		for i := 0; i < len(canonical); i++ {
			ch := canonical[i]
			if ch >= 'a' && ch <= 'f' && (upperMask&(1<<uint(i%32))) != 0 {
				ch = ch - 'a' + 'A'
			}
			b.WriteByte(ch)
		}
		padded := strings.Repeat(" ", int(leadSpaces%4)) + b.String() + strings.Repeat(" ", int(tailSpaces%4))

		got, err := NormalizeUUID(padded)
		if err != nil || got != canonical {
			t.Logf("valid UUID %q failed: got=%q err=%v", padded, got, err)
			return false
		}

		// Apply systematic structural or character corruptions.
		corrupt := []byte(canonical)
		switch mutationKind % 4 {
		case 0:
			// Wrong length (shorter)
			if _, cErr := NormalizeUUID(canonical[:35]); cErr == nil {
				return false
			}
		case 1:
			// Wrong length (longer)
			if _, cErr := NormalizeUUID(canonical + "0"); cErr == nil {
				return false
			}
		case 2:
			// Corrupt a mandatory separator at index 8, 13, 18, or 23
			sepIdx := []int{8, 13, 18, 23}[int(upperMask)%4]
			corrupt[sepIdx] = '_'
			if _, cErr := NormalizeUUID(string(corrupt)); cErr == nil {
				return false
			}
		default:
			// Corrupt a hex slot (never a hyphen slot) with non-hex character
			hexSlots := []int{0, 7, 9, 14, 19, 24, 35}
			slot := hexSlots[int(upperMask)%len(hexSlots)]
			corrupt[slot] = 'g'
			if _, cErr := NormalizeUUID(string(corrupt)); cErr == nil {
				return false
			}
		}

		return true
	}

	if err := quick.Check(prop, &quick.Config{MaxCount: 250}); err != nil {
		t.Fatalf("property failed: %v", err)
	}
}
