package metrics

import (
	"encoding/json"
	"reflect"
	"testing"
)

// Whatever flatObject accepts must decode exactly as encoding/json does.
func FuzzFlatObject(f *testing.F) {
	for _, s := range []string{`{}`, `{"tool":"Bash","bytes":12}`, `{"a":true,"b":false,"c":null,"d":-1.5e+3}`,
		`{"a":"é <","b":"x"}`, `{"a":{"b":1}}`, `{"a":[1]}`, `{"a":01}`, `{"a":1.}`, `{"a":.5}`, `{"a":+1}`, `{"a":-}`,
		`{"a":1e}`, `{"a":1e999}`, `{"a":1,"a":2}`, `{"a":1,}`, `{"a":1}x`, `{"a" :1}`, ` {"a":1}`, `{"a":tru}`, `null`, `[]`,
		"{\"a\":\"\x01\"}", "{\"a\":\"\xff\"}", `{"a":"b`, `{`, ``, `{"a":NaN}`, `{"a":0x1}`, `{"a":1_0}`, `{"a":Inf}`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got, ok := flatObject(s)
		if !ok {
			return
		}
		var want map[string]any
		if err := json.Unmarshal([]byte(s), &want); err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%q: %#v, encoding/json %#v %v", s, got, want, err)
		}
	})
}

func TestFlatObjectTakesStoredMetadata(t *testing.T) {
	raw, err := json.Marshal(map[string]any{"level": "item", "tool": "command", "exit_code": int64(1), "used_percent": 12.5,
		"call_missing": true, "message_id": "msg_01ABC", "none": nil})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := flatObject(string(raw)); !ok {
		t.Fatalf("fast path refused %s", raw)
	}
}
