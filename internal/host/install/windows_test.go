package install

import (
	"encoding/binary"
	"encoding/xml"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestWindowsArg(t *testing.T) {
	for in, want := range map[string]string{
		``:                       `""`,
		`plain`:                  `plain`,
		`C:\Program Files\o.exe`: `"C:\Program Files\o.exe"`,
		`a "b"`:                  `"a \"b\""`,
		`C:\dir with space\`:     `"C:\dir with space\\"`,
	} {
		if got := WindowsArg(in); got != want {
			t.Errorf("WindowsArg(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestTaskXML(t *testing.T) {
	task := TaskXMLText(Spec{Binary: `C:\Users\u\AppData\Local\Outpost\outpost-host.exe`,
		Env: map[string]string{"OUTPOST_ISSUER": "https://a?b&c"}}, `PC\u`, `C:\Users\u\AppData\Local\outpost-host\outpost-host.log`)
	// encoding/xml takes no UTF-16 declaration: the text is checked as it is before encoding.
	body := strings.Replace(task, `encoding="UTF-16"`, `encoding="UTF-8"`, 1)
	if err := xml.Unmarshal([]byte(body), new(any)); err != nil {
		t.Fatalf("task is not XML: %v\n%s", err, task)
	}
	for _, want := range []string{
		"<UserId>PC\\u</UserId>",
		"<LogonType>InteractiveToken</LogonType>",
		"<RunLevel>LeastPrivilege</RunLevel>",
		`\System32\conhost.exe</Command>`,
		`<Arguments>--headless C:\Users\u\AppData\Local\Outpost\outpost-host.exe run --log-file C:\Users\u\AppData\Local\outpost-host\outpost-host.log --env OUTPOST_ISSUER=https://a?b&amp;c</Arguments>`,
	} {
		if !strings.Contains(task, want) {
			t.Errorf("task lacks %q:\n%s", want, task)
		}
	}
}

func TestUTF16File(t *testing.T) {
	b := utf16File("<é>")
	if binary.LittleEndian.Uint16(b) != 0xfeff {
		t.Fatalf("no byte order mark: % x", b[:2])
	}
	units := make([]uint16, (len(b)-2)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(b[2+2*i:])
	}
	if got := string(utf16.Decode(units)); got != "<é>" {
		t.Fatalf("decoded %q", got)
	}
}
