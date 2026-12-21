package loop

import "testing"

func TestChatGPTRouting(t *testing.T) {
	a := &Agent{meta: newMeta()}
	first := get(a.meta, "session_id").(string)
	a.ensureRoutingID()
	if first != get(a.meta, "session_id") {
		t.Fatal("rotated during resume")
	}
	if first == get(newMeta(), "session_id") {
		t.Fatal("shared session ID")
	}
	a.meta.Set("session_id", "unsafe\nvalue")
	a.ensureRoutingID()
	if len(get(a.meta, "session_id").(string)) != 32 {
		t.Fatal("legacy ID not repaired")
	}
}
