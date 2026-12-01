package engine

import (
	"bufio"
	"encoding/json"
	"io"
	"testing"
)

// fakeTSServer constructs a TSServer whose stdin/stdout are in-memory pipes.
// A goroutine parses requests and replies with scripted responses, exercising
// the real seq/request_seq correlation logic.
func fakeTSServer(t *testing.T, responder func(req map[string]any) map[string]any) (*TSServer, func()) {
	t.Helper()
	toServerR, toServerW := io.Pipe()
	fromServerR, fromServerW := io.Pipe()

	srv := &TSServer{
		stdin:  toServerW,
		stdout: bufio.NewReader(fromServerR),
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		dec := json.NewDecoder(toServerR)
		enc := json.NewEncoder(fromServerW)
		for {
			var req map[string]any
			if err := dec.Decode(&req); err != nil {
				return
			}
			resp := responder(req)
			resp["type"] = "response"
			resp["request_seq"] = req["seq"]
			resp["command"] = req["command"]
			if _, ok := resp["success"]; !ok {
				resp["success"] = true
			}
			_ = enc.Encode(resp)
		}
	}()
	return srv, func() {
		toServerW.Close()
		fromServerW.Close()
		<-done
	}
}

func TestTSServerRequestCorrelation(t *testing.T) {
	srv, cleanup := fakeTSServer(t, func(req map[string]any) map[string]any {
		if req["command"] == "definition" {
			return map[string]any{"body": []map[string]any{{
				"file": "D:/proj/model.ts", "start": map[string]int{"line": 3, "offset": 10},
			}}}
		}
		return map[string]any{}
	})
	defer cleanup()

	if err := srv.Configure(2048); err != nil {
		t.Fatal(err)
	}
	if err := srv.Open("D:/proj/app.ts", "const x = 1;"); err != nil {
		t.Fatal(err)
	}
	defs, err := srv.Definition(Location{File: "D:/proj/app.ts", Line: 1, Offset: 7})
	if err != nil {
		t.Fatal(err)
	}
	if len(defs) != 1 || defs[0].File != "D:/proj/model.ts" || defs[0].Line != 3 {
		t.Fatalf("unexpected definitions: %+v", defs)
	}
}

func TestTSServerErrorResponse(t *testing.T) {
	srv, cleanup := fakeTSServer(t, func(req map[string]any) map[string]any {
		return map[string]any{"success": false, "message": "boom"}
	})
	defer cleanup()
	if err := srv.Open("x.ts", "x"); err == nil {
		t.Fatal("expected error from failed response")
	}
}

func TestDetectAndSupportsLSP(t *testing.T) {
	for _, tc := range []struct {
		version string
		want    bool
	}{
		{"5.6.3", false}, {"6.0.0", false}, {"", false}, {"7.0.0", true}, {"7.1.0-beta", true},
	} {
		if got := SupportsLSP(tc.version); got != tc.want {
			t.Errorf("SupportsLSP(%q) = %t, want %t", tc.version, got, tc.want)
		}
	}
}
