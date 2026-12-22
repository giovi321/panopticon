package disks

import (
	"strings"

	"github.com/giovi321/panopticon/internal/state"
)

// Device is the device part of a disk's name: "sda" of "Disk sda". A name
// set in the agent's config comes back as it is.
func Device(name string) string {
	return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(name), "Disk "))
}

// Label names a disk serial first, with the device in brackets:
// "SER0001 (sda)". gone, for a removed or silent disk whose device name may
// already belong to another disk, gives "SER0001 (was sda)". Without a
// serial it is the device alone; without a device, the serial alone.
func Label(serial, device string, gone bool) string {
	serial, device = strings.TrimSpace(serial), strings.TrimSpace(device)
	switch {
	case serial == "":
		return device
	case device == "" || strings.EqualFold(device, serial):
		return serial
	case gone:
		return serial + " (was " + device + ")"
	}
	return serial + " (" + device + ")"
}

// RowLabel is Label for a disk row: "Disk SER0001 (sda)" for an agent name
// of the form "Disk sda", "SER0001 (name)" for a name from the config, and
// the name unchanged without a serial.
func RowLabel(r Row) string {
	if strings.TrimSpace(r.Serial) == "" {
		return r.Name
	}
	l := Label(r.Serial, Device(r.Name), false)
	if strings.HasPrefix(strings.TrimSpace(r.Name), "Disk ") || strings.TrimSpace(r.Name) == "" {
		return "Disk " + l
	}
	return l
}

// Find returns the row of one disk of a host.
func Find(st *state.State, node, component string) (Row, bool) {
	for _, r := range Collect(st, node) {
		if r.ID == component {
			return r, true
		}
	}
	return Row{}, false
}

// SerialFirst rewrites a text about a disk so the disk is named serial
// first: the first "Disk sda" (or the disk's own name) becomes
// "Disk SER0001 (sda)". A text that already holds the serial, or that names
// the disk in no known way, comes back unchanged.
func SerialFirst(text string, r Row) string {
	serial := strings.TrimSpace(r.Serial)
	if serial == "" || strings.Contains(text, serial) {
		return text
	}
	dev := Device(r.Name)
	for _, from := range []string{r.Name, "Disk " + dev} {
		if strings.TrimSpace(from) == "" || from == "Disk " {
			continue
		}
		if i := wordIndex(text, from); i >= 0 {
			to := Label(serial, dev, false)
			if strings.HasPrefix(from, "Disk ") {
				to = "Disk " + to
			}
			return text[:i] + to + text[i+len(from):]
		}
	}
	return text
}

// wordIndex is the first index of word in text that is not followed by a
// letter or digit, so "Disk sda" does not match inside "Disk sdab".
func wordIndex(text, word string) int {
	for off := 0; off <= len(text); {
		i := strings.Index(text[off:], word)
		if i < 0 {
			return -1
		}
		end := off + i + len(word)
		if end == len(text) || !isWordByte(text[end]) {
			return off + i
		}
		off += i + 1
	}
	return -1
}

func isWordByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_' || b == '-'
}
