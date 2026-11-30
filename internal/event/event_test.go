package event

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNewAndDecode(t *testing.T) {
	e := New(TaskStarted, "a", StartedData{Attempt: 2, TokenHash: "h"})
	var d StartedData
	if err := e.Decode(&d); err != nil {
		t.Fatal(err)
	}
	if d != (StartedData{Attempt: 2, TokenHash: "h"}) {
		t.Errorf("decoded %+v", d)
	}
}

// The envelope is a public contract (§5.1, §11.1): fixed fields, payload in data.
func TestEnvelope(t *testing.T) {
	line, err := json.Marshal(New(TaskDone, "a", nil))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"seq":`, `"time":`, `"type":"task.done"`, `"task_id":"a"`} {
		if !strings.Contains(string(line), want) {
			t.Errorf("%s lacks %s", line, want)
		}
	}
	if strings.Contains(string(line), `"data"`) || strings.Contains(string(line), `"attempt"`) {
		t.Errorf("%s has data or attempt it was not given", line)
	}
}

func TestDecodeErrorNamesEvent(t *testing.T) {
	e := Event{Seq: 7, Type: MilestoneReached, Data: json.RawMessage(`{"milestone":1}`)}
	var d MilestoneData
	if err := e.Decode(&d); err == nil || !strings.Contains(err.Error(), "event 7") {
		t.Errorf("Decode = %v, want an error naming event 7", err)
	}
}
