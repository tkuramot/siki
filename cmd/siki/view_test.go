package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/tkuramot/siki/internal/core"
)

func TestPrintGet(t *testing.T) {
	v := taskView(&core.Task{
		ID: "a", State: core.Active, Attempt: 2, TokenHash: "secret",
		Outputs: map[string]string{"ref": "abc"},
	})
	tests := []struct {
		name    string
		path    string
		want    string
		wantErr bool
	}{
		{name: "string prints raw", path: "outputs.ref", want: "abc\n"},
		{name: "number", path: "attempt", want: "2\n"},
		{name: "object prints as JSON", path: "outputs", want: `{"ref":"abc"}` + "\n"},
		{name: "missing path", path: "outputs.nope", wantErr: true},
		{name: "array index out of range", path: "deps.0", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			err := printGet(&out, v, tt.path)
			if (err != nil) != tt.wantErr || out.String() != tt.want {
				t.Errorf("printGet = %q, %v; want %q, wantErr %v", out.String(), err, tt.want, tt.wantErr)
			}
		})
	}
}

// The task JSON has every contract field, never the token (§6.3).
func TestTaskViewContract(t *testing.T) {
	data, err := json.Marshal(taskView(&core.Task{ID: "a", State: core.Pending, TokenHash: "secret"}))
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	want := `{"id":"a","title":"","in_plan":false,"state":"pending","attempt":0,"deps":[],"milestones":[],"resources":[],"vars":{},"outputs":{}}`
	if strings.Contains(got, "secret") {
		t.Errorf("task JSON contains the token: %s", got)
	}
	if got != want {
		t.Errorf("task JSON = %s\nwant %s", got, want)
	}
}
