package disks

import "testing"

func TestLabel(t *testing.T) {
	cases := []struct {
		serial, device string
		gone           bool
		want           string
	}{
		{"SER0001", "sda", false, "SER0001 (sda)"},
		{"SER0001", "sda", true, "SER0001 (was sda)"},
		{"", "sda", false, "sda"},
		{"SER0001", "", false, "SER0001"},
		{" SER0001 ", " sda ", false, "SER0001 (sda)"},
	}
	for _, c := range cases {
		if got := Label(c.serial, c.device, c.gone); got != c.want {
			t.Errorf("Label(%q, %q, %v) = %q, want %q", c.serial, c.device, c.gone, got, c.want)
		}
	}
	if Device("Disk sdf") != "sdf" || Device("Backup drive") != "Backup drive" {
		t.Error("Device")
	}
}

func TestRowLabel(t *testing.T) {
	if got := RowLabel(Row{Name: "Disk sda", Serial: "SER0001"}); got != "Disk SER0001 (sda)" {
		t.Errorf("%q", got)
	}
	if got := RowLabel(Row{Name: "Backup", Serial: "SER0001"}); got != "SER0001 (Backup)" {
		t.Errorf("%q", got)
	}
	if got := RowLabel(Row{Name: "Disk sda"}); got != "Disk sda" {
		t.Errorf("%q", got)
	}
}

func TestSerialFirst(t *testing.T) {
	r := Row{Name: "Disk sda", Serial: "SER0001"}
	cases := map[string]string{
		"host1 Disk sda SMART verdict at 3":          "host1 Disk SER0001 (sda) SMART verdict at 3",
		"host1 Disk sda: 12 ZFS errors (tank)":       "host1 Disk SER0001 (sda): 12 ZFS errors (tank)",
		"host1 Disk sdab Temperature at 50":          "host1 Disk sdab Temperature at 50",
		"host1 Disk SER0001 (sda) health score at 9": "host1 Disk SER0001 (sda) health score at 9",
		"host1 CPU at 90":                            "host1 CPU at 90",
	}
	for in, want := range cases {
		if got := SerialFirst(in, r); got != want {
			t.Errorf("SerialFirst(%q) = %q, want %q", in, got, want)
		}
	}
	if got := SerialFirst("host1 Disk sda x", Row{Name: "Disk sda"}); got != "host1 Disk sda x" {
		t.Errorf("no serial: %q", got)
	}
	if got := SerialFirst("host1 Backup Temperature", Row{Name: "Backup", Serial: "SER0001"}); got != "host1 SER0001 (Backup) Temperature" {
		t.Errorf("config name: %q", got)
	}
}
