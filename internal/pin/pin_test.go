package pin

import (
	"strings"
	"testing"
)

func TestHashVerify(t *testing.T) {
	h, err := Hash("1234")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "pbkdf2-sha256$600000$") {
		t.Fatalf("unexpected encoding %q", h)
	}
	if !Verify(h, "1234") {
		t.Error("correct PIN rejected")
	}
	for _, bad := range []string{"", "1235", "123", "12345", "1234 "} {
		if Verify(h, bad) {
			t.Errorf("wrong PIN %q accepted", bad)
		}
	}
	h2, _ := Hash("1234")
	if h == h2 {
		t.Error("two hashes of the same PIN must differ (random salt)")
	}
}

func TestVerifyMalformed(t *testing.T) {
	good, _ := hashWith("1234", 1000)
	parts := strings.Split(good, "$")
	for name, enc := range map[string]string{
		"empty":        "",
		"garbage":      "nonsense",
		"wrong scheme": "md5$1000$" + parts[2] + "$" + parts[3],
		"few parts":    "pbkdf2-sha256$1000$" + parts[2],
		"many parts":   good + "$x",
		"iter nan":     "pbkdf2-sha256$abc$" + parts[2] + "$" + parts[3],
		"iter zero":    "pbkdf2-sha256$0$" + parts[2] + "$" + parts[3],
		"iter huge":    "pbkdf2-sha256$999999999999$" + parts[2] + "$" + parts[3],
		"bad salt":     "pbkdf2-sha256$1000$!!$" + parts[3],
		"empty salt":   "pbkdf2-sha256$1000$$" + parts[3],
		"bad hash":     "pbkdf2-sha256$1000$" + parts[2] + "$!!",
		"empty hash":   "pbkdf2-sha256$1000$" + parts[2] + "$",
	} {
		if Verify(enc, "1234") {
			t.Errorf("%s: malformed hash accepted", name)
		}
	}
	if !Verify(good, "1234") {
		t.Error("low-iteration hash should verify")
	}
}

func TestValidate(t *testing.T) {
	for in, ok := range map[string]bool{
		"1234": true, "123456": true, "000000": true,
		"": false, "123": false, "1234567": false, "12a4": false, "12 4": false, "١٢٣٤": false,
	} {
		if (Validate(in) == nil) != ok {
			t.Errorf("Validate(%q) ok=%v, want %v", in, !ok, ok)
		}
	}
}
