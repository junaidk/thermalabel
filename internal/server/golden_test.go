package server

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"os"
	"reflect"
	"testing"
)

var update = flag.Bool("update", false, "write static/testdata/jobs.json")

const goldenPath = "static/testdata/jobs.json"

// goldenJob is one print request and all the bytes that it writes to the
// printer. The JavaScript tests use the same file.
type goldenJob struct {
	Name    string       `json:"name"`
	Payload printRequest `json:"payload"`
	Writes  []string     `json:"writes"`
}

// patternPixels returns packed rows that are different in each row and byte.
func patternPixels(width, height int) string {
	bpl := width / 8
	raw := make([]byte, bpl*height)
	for y := 0; y < height; y++ {
		for b := 0; b < bpl; b++ {
			raw[y*bpl+b] = byte(y*7 + b*31)
		}
		raw[y*bpl] |= 0x80 // x=0 burns
	}
	return base64.StdEncoding.EncodeToString(raw)
}

func TestGoldenJobs(t *testing.T) {
	cases := []struct {
		name          string
		height, typ   int
		gapMM, feedMM float64
	}{
		{"gap", 16, 2, 2, 0},
		{"partial-last-packet", 18, 2, 2.5, 0},
		{"tall-with-feed", 320, 2, 2, 1.5},
		{"continuous", 278, 1, 2, 0},
	}
	var got []goldenJob
	for _, c := range cases {
		job := goldenJob{Name: c.name, Payload: printRequest{
			Width: 96, Height: c.height, Pixels: patternPixels(96, c.height),
			Density: 39, FeedMM: c.feedMM, LabelType: c.typ, LabelLenMM: 40, GapMM: c.gapMM,
		}}
		body, err := json.Marshal(job.Payload)
		if err != nil {
			t.Fatal(err)
		}
		conn := &fakeConn{status: widthStatus(96)}
		h := newTestServer(&fakeConnector{conn: conn}).Handler()
		do(t, h, "POST", "/api/connect", `{"addr":"u","name":"p"}`)
		if rr := do(t, h, "POST", "/api/print", string(body)); rr.Code != 200 {
			t.Fatalf("%s: print code = %d, body=%s", c.name, rr.Code, rr.Body)
		}
		for _, w := range conn.writes {
			job.Writes = append(job.Writes, hex.EncodeToString(w))
		}
		got = append(got, job)
	}
	if *update {
		out, err := json.MarshalIndent(got, "", " ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(goldenPath, append(out, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatal(err)
	}
	var want []goldenJob
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("print jobs differ from %s; run with -update if this is correct", goldenPath)
	}
}
