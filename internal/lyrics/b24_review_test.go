package lyrics

import "testing"

func TestB24Duet(t *testing.T) {
	text := "[00:01.00]男：第一段\n[00:01.00]女：回应一\n[00:03.00]男：第二段\n[00:03.00]女：回应二\n[00:05.00]尾声\n"
	lines := FromText(text)
	if len(lines) != 5 {
		t.Errorf("five single-language lines became %d, second voice labeled as translation %q", len(lines), lines[0].Translation)
	}
}
