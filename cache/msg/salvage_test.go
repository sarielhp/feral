package msg

import (
	"bytes"
	"os"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/message_info"
)

// Damage in the middle of the index used to end it there: every record behind
// it was dropped on the next load, the user's decisions with them.
func TestDamageDoesNotLoseTheDecisionsBehindIt(t *testing.T) {
	record := func(id string, override uint8) []byte {
		var buf bytes.Buffer
		if err := message_info.WriteOne(&buf, id, message_info.Compact{Date: 20261101, Override: override}); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	torn := record("torn-message-id", message_info.OverrideNone)
	flipped := record("flipped", message_info.OverrideNone)
	flipped[1] = 0xEE // the length of the ID
	for name, damage := range map[string][]byte{
		"a stray byte": {0xFF}, "a record cut short": torn[:len(torn)-6], "a length no ID has": flipped,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			log := append(record("before", message_info.OverrideHam), damage...)
			log = append(log, record("after1", message_info.OverrideSpam)...)
			log = append(log, record("after2", message_info.OverrideHam)...)
			if err := os.WriteFile(binPath(dir), log, 0o600); err != nil {
				t.Fatal(err)
			}
			for id, want := range map[email.ID]Override{"before": OverrideHam, "after1": OverrideSpam, "after2": OverrideHam} {
				if info, err := GetInfo(cachedir.At(dir), id); err != nil || info.Override != want {
					t.Errorf("%s: %+v, %v; want override %v", id, info, err, want)
				}
			}
			kept, err := message_info.ReadFromFile(binPath(dir))
			delete(kept, "torn-message-id") // it lost only its last bytes
			if err != nil || len(kept) != 3 {
				t.Errorf("the rewritten index holds %v, %v; want the 3 records", kept, err)
			}
		})
	}
}
