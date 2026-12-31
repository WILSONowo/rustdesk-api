package diagnostics

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func point(v uint32) *uint32 { return &v }
func example(i int) Report {
	return Report{Schema: 1, Trace: fmt.Sprintf("%032x", i), Role: "viewer", Version: "1.0.0", OS: "windows", Arch: "x86_64", State: "ended", Seq: 4, Duration: 3200,
		Initial: "relay", Route: "quic6", Changes: []Change{{60, "relay", "initial"}, {1450, "quic6", "switch"}}, Switches: 1, Codec: "av1", Encoder: "unknown", Acceleration: "unknown", Capture: "unknown",
		Stages: Stages{Signal: point(45), Offer: point(10), Transport: point(60), Secure: point(100), Challenge: point(108), Login: point(1108), Received: point(1200), Decoded: point(1220), Submitted: point(1221), Painted: point(1240), Split: point(1450)},
		Flags:  63, NAT: 2, SplitActive: true, Offers: 1, Responses: 1, Probes: 2, Replies: 1, FPS: point(57), Kbps: point(2100), RTT: point(33), Loss: point(5)}
}
func exampleHost(i int) Report {
	r := example(i)
	r.Role = "host"
	r.OS = "linux"
	r.Capture = "x11"
	r.Acceleration = "cpu"
	r.Encoder = "software"
	r.Stages = Stages{Login: point(1050), Capture: point(1060), Encoded: point(1110), Split: point(1420)}
	return r
}
func openTest(t testing.TB) *Store {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
func TestRevFPSBoundary(t *testing.T) {
	for _, fps := range []uint32{0, 5, 75, 120, 121, 143, 144, 145} {
		r := example(1)
		r.Schema = 2
		r.Version = "1.1.6"
		r.Detail = &Detail{Windows: []Window{{MS: 1000, Path: "tcp6", Target: point(fps), Ceiling: point(fps)}}}
		b, _ := json.Marshal(r)
		if _, err := Parse(b); (err == nil) != (fps <= 144) {
			t.Fatalf("fps %d: %v", fps, err)
		}
	}
}
func TestWireAndClientFixture(t *testing.T) {
	r := example(1)
	good, _ := json.Marshal(r)
	if _, err := Parse(good); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		"", string(good) + "[]", strings.Repeat(" ", MaxBody) + string(good),
		strings.Replace(string(good), `"trace":`, `"email":"no","trace":`, 1),
		strings.Replace(string(good), `"duration_ms":`, `"duration_ms":0,"duration_ms":`, 1),
		strings.Replace(string(good), `"flags":63`, `"flags":null`, 1),
		strings.Replace(string(good), `"signal":45`, `"SIGNAL":45`, 1),
		strings.Replace(string(good), `"signal":45`, `"signal":45,"signal":45`, 1),
		strings.Replace(string(good), `"signal":45`, `"signal":-1`, 1),
		strings.Replace(string(good), `"signal":45`, `"signal":4000`, 1),
		strings.Replace(string(good), `"route":"quic6"`, `"route":"192.0.2.1"`, 1),
		strings.Replace(string(good), `"issue":""`, `"issue":"example@invalid"`, 1),
		strings.Replace(string(good), `"loss_permille":5`, `"loss_permille":1001`, 1),
		strings.Replace(string(good), `"trace":"`, `"trace":"F`, 1),
		strings.Replace(string(good), `"os":"windows"`, `"os":"custom"`, 1),
		strings.Replace(string(good), `"changes":[`, `"changes":[`+strings.Repeat(`{"ms":0,"path":"relay","cause":"initial"},`, 17), 1),
	} {
		if _, err := Parse([]byte(bad)); !errors.Is(err, ErrInvalid) {
			t.Errorf("invalid payload accepted: %.100s", bad)
		}
	}
}
func TestRustPair(t *testing.T) {
	path := os.Getenv("REV_TEST_SYNTHETIC_TRACE")
	if path == "" {
		t.Skip("optional fixture from client native tests")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var rows []json.RawMessage
	if json.Unmarshal(data, &rows) != nil || len(rows) != 2 {
		t.Fatal("invalid fixture")
	}
	store := openTest(t)
	ctx := context.Background()
	now := time.Now()
	for _, body := range rows {
		r, err := Parse(body)
		if err != nil {
			t.Fatal(err)
		}
		if err = store.Save(ctx, r, now); err != nil {
			t.Fatal(err)
		}
	}
	page, err := store.Sessions(ctx, Query{Filter: Filter{Days: 7}}, now)
	if err != nil || len(page.Items) != 1 || !page.Items[0].Paired {
		t.Fatal("client/server mismatch", err)
	}
}

func TestOutOfOrderAndDualRoles(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	now := time.Now()
	v := example(1)
	step := v
	step.Seq = 1
	step.State = "connected"
	step.Switches = 0
	step.Route = step.Initial
	step.Changes = step.Changes[:1]
	for _, r := range []Report{step, exampleHost(1), v, step, v, exampleHost(2)} {
		if err := s.Save(ctx, r, now); err != nil {
			t.Fatal(err)
		}
	}
	invalid := v
	invalid.Seq = 8
	invalid.State = "sample"
	if err := s.Save(ctx, invalid, now); err != nil {
		t.Fatal(err)
	}
	pair, err := s.Detail(ctx, v.Trace, now)
	if err != nil || pair.Viewer.Report.State != "ended" || pair.Host == nil {
		t.Fatal(err)
	}
	p, err := s.Sessions(ctx, Query{Filter: Filter{Days: 7}}, now)
	if err != nil || len(p.Items) != 2 || p.Items[0].Role != "host" || !p.Items[1].Paired {
		t.Fatal(err, p)
	}
	overview, err := s.Summary(ctx, Filter{Days: 7}, now)
	if err != nil || overview.Total.Attempts != 1 || overview.Total.Authenticated != 1 || overview.Total.Hosts != 2 || overview.Total.Direct != 0 || overview.Total.FinalDirect != 1 || overview.Total.FPS.Sum != 57 || overview.Total.Waiting.Sum != 1000 || overview.Total.Encode.Sum != 100 || *overview.Timing["first_frame"].P50 != 1240 || *overview.Timing["without_auth"].P95 != 240 {
		t.Fatal(err, overview)
	}
	osFilter, err := s.Summary(ctx, Filter{Days: 7, OS: "linux"}, now)
	if err != nil || osFilter.Total.Attempts != 0 || osFilter.Total.Hosts != 2 {
		t.Fatal(err, osFilter)
	}
	if _, err = s.Sessions(ctx, Query{Filter: Filter{Days: 7}, Route: "' OR 1"}, now); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err = s.Summary(ctx, Filter{Days: 365}, now); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

func TestPruneAtomicRetentionAndRestart(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 5, 19, 10, 0, 0, 0, time.UTC)
	for i := 1; i <= 263; i++ {
		if err = s.Save(ctx, example(i), now); err != nil {
			t.Fatal(err)
		}
	}
	next := now.Add(RawTTL + time.Second)
	if data, err := s.Detail(ctx, example(1).Trace, next); err != nil || data != nil {
		t.Fatal("expiry not enforced before maintenance")
	}
	if _, err = s.db.Exec("CREATE TRIGGER fail_cleanup BEFORE DELETE ON sessions BEGIN SELECT RAISE(ABORT,'test'); END"); err != nil {
		t.Fatal(err)
	}
	if s.Prune(ctx, next) == nil {
		t.Fatal("prune failpoint was ignored")
	}
	var live, rolled int
	if err = s.db.QueryRow("SELECT (SELECT COUNT(*) FROM sessions),(SELECT COUNT(*) FROM aggregates)").Scan(&live, &rolled); err != nil || live != 263 || rolled != 0 {
		t.Fatal("lost atomicity", err, live, rolled)
	}
	if _, err = s.db.Exec("DROP TRIGGER fail_cleanup"); err != nil {
		t.Fatal(err)
	}
	if err = s.Prune(ctx, next); err != nil {
		t.Fatal(err)
	}
	if err = s.Prune(ctx, next); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	overview, err := s.Summary(ctx, Filter{Days: 30}, next)
	if err != nil || overview.Total.Attempts != 263 || overview.Total.Direct != 0 || overview.Total.FinalDirect != 263 ||
		overview.Total.Authenticated != 263 || overview.Timing["first_frame"].N != 263 || overview.Timing["first_frame"].Sum != 263*1240 || *overview.Timing["first_frame"].P95 != 1240 {
		t.Fatal(err, overview)
	}
	var payload []byte
	if err = s.db.QueryRow("SELECT payload FROM aggregates").Scan(&payload); err != nil || bytes.Contains(payload, []byte(example(1).Trace)) || bytes.Contains(payload, []byte(`"trace"`)) {
		t.Fatal("raw identifiers retained", err)
	}
	if err = s.Prune(ctx, now.Add(91*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err = s.db.QueryRow("SELECT COUNT(*) FROM aggregates").Scan(&rolled); err != nil || rolled != 0 {
		t.Fatal("90 day retention", err)
	}
	if info, e := os.Stat(filepath.Join(dir, "sessions.sqlite")); e != nil || info.Mode().Perm()&0077 != 0 {
		t.Fatal("permissions", e)
	}
}
func TestConcurrentAndCursor(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	now := time.Now()
	var wg sync.WaitGroup
	for i := 0; i < 46; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := s.Save(ctx, example(i), now); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	q := Query{Filter: Filter{Days: 1}, Scope: "relay"}
	p, err := s.Sessions(ctx, q, now)
	if err != nil || len(p.Items) != pageSize || p.Next == 0 {
		t.Fatal(err, len(p.Items))
	}
	q.Before = p.Next
	second, err := s.Sessions(ctx, q, now)
	if err != nil || len(second.Items) != 16 || second.Next != 0 {
		t.Fatal(err, len(second.Items))
	}
	seen := map[string]bool{}
	for _, r := range append(p.Items, second.Items...) {
		if seen[r.Trace] {
			t.Fatal("duplicate")
		}
		seen[r.Trace] = true
	}
}

func BenchmarkDecode(b *testing.B) {
	data, _ := json.Marshal(example(1))
	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Parse(data); err != nil {
			b.Fatal(err)
		}
	}
}
func BenchmarkStore(b *testing.B) {
	s := openTest(b)
	now := time.Now()
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := s.Save(ctx, example(i), now.AddDate(0, 0, i/DailyLimit)); err != nil {
			b.Fatal(err)
		}
	}
}
func BenchmarkSummary1000(b *testing.B) {
	benchmarkSummary(b, 1000, 7)
}

// Exercise a cold overview at the normal per-day admission ceiling.
// go test -run '^$' -bench '^BenchmarkFullWindow$' -benchtime=1x
func BenchmarkFullWindow(b *testing.B) {
	benchmarkSummary(b, DailyLimit*int(RawTTL/(24*time.Hour)), AggregateDays)
}

func benchmarkSummary(b *testing.B, total, days int) {
	s := openTest(b)
	now := time.Now()
	ctx := context.Background()
	for i := 0; i < total; i++ {
		if err := s.Save(ctx, example(i+1), now.AddDate(0, 0, -i/DailyLimit)); err != nil {
			b.Fatal(err)
		}
	}
	if total >= DailyLimit && !errors.Is(s.Save(ctx, example(total+1), now), ErrCapacity) {
		b.Fatal("daily admission limit did not apply")
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		clear(s.cache)
		out, err := s.Summary(ctx, Filter{Days: days}, now)
		if err != nil || int(out.Total.Attempts) != total {
			b.Fatalf("summary count mismatch or error %v", err)
		}
	}
	b.StopTimer()
	// Exercise the actual admin response encoding as well as the cache hit.
	start := time.Now()
	const repeats = 200
	for i := 0; i < repeats; i++ {
		out, err := s.Summary(ctx, Filter{Days: days}, now)
		if err != nil || int(out.Total.Attempts) != total {
			b.Fatal("cached overview mismatch")
		}
		if _, err := json.Marshal(out); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(time.Since(start).Nanoseconds())/repeats, "ns/cached+json")
}

func FuzzParse(f *testing.F) {
	original, _ := json.Marshal(example(0))
	f.Add(original)
	f.Add([]byte("{}"))
	f.Add([]byte(`{"changes":[null]}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		if r, err := Parse(data); err == nil {
			body, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = Parse(body); err != nil {
				t.Fatal("accepted noncanonical report")
			}
		}
	})
}

func TestReleaseVersions(t *testing.T) {
	ctx, now := context.Background(), time.Now()
	store := openTest(t)
	for i, v := range []string{"1.0.10", "1.0.11", "2.1.123"} {
		r := example(i + 1)
		r.Version = v
		if !r.valid() {
			t.Fatal(v)
		}
		r.Schema = 2
		r.Detail = &Detail{Windows: []Window{{MS: 2000, Path: "tcp6", NoFrameMS: point(40)}}}
		if err := store.Save(ctx, r, now); err != nil {
			t.Fatal(err)
		}
	}
	view, err := store.Summary(ctx, Filter{Days: 7, Version: "1.0.11"}, now)
	if err != nil || strings.Join(view.Versions, ",") != "1.0.10,1.0.11,2.1.123" {
		t.Fatal("version filter", err)
	}
	for _, v := range []string{"", "not-a-version", "1.2.3.4", "1.2.3@example.com"} {
		r := example(10)
		r.Version = v
		if r.valid() {
			t.Fatal("accepted non-version label")
		}
	}
}

func TestWindowColor117(t *testing.T) {
	r := example(77)
	r.Schema = 2
	r.Detail = &Detail{Windows: []Window{{MS: 1000, Path: "tcp6", Codec: "h264", PixelPath: "420"}}}
	b, _ := json.Marshal(r)
	if _, err := Parse(b); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"h264", "420"} {
		if _, err := Parse([]byte(strings.ReplaceAll(string(b), `"`+key+`"`, `"freeform"`))); err == nil {
			t.Fatal(key)
		}
	}
	if validPixelPath("viewer", "nvenc444") || validPixelPath("host", "avc_joined") {
		t.Fatal("role mismatch")
	}
}

func TestQualityWindowRoundTrip(t *testing.T) {
	r := example(77)
	r.Schema = 2
	r.Version = "1.0.2"
	r.Detail = &Detail{Windows: []Window{{MS: 1000, Path: "tcp6", FPS: point(51)}}}
	b, _ := json.Marshal(r)
	if _, err := Parse(b); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{strings.Replace(string(b), "tcp6", "deviceName", 1), strings.Replace(string(b), `"ms":1000`, `"ms":4000`, 1), strings.Replace(string(b), `"manual":false`, `"manual":false,"ip":"x"`, 1)} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Fatal("accepted invalid V2")
		}
	}
	s, err := Open(filepath.Join(t.TempDir(), "v2.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now()
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if err = s.Save(ctx, r, now); err != nil {
			t.Fatal(err)
		}
	}
	d, err := s.Detail(ctx, r.Trace, now)
	if err != nil || len(d.Viewer.Report.Detail.Windows) != 1 {
		t.Fatal(err)
	}
	d, err = s.Detail(ctx, r.Trace, now.Add(73*time.Hour))
	if err != nil || len(d.Viewer.Report.Detail.Windows) != 0 {
		t.Fatal(err)
	}
}

func BenchmarkMP6WindowParse(b *testing.B) {
	r := example(1)
	r.Schema = 2
	r.Version = "1.0.2"
	r.Detail = &Detail{}
	for i := 1; i <= 8; i++ {
		r.Detail.Windows = append(r.Detail.Windows, Window{MS: uint32(i * 300), Path: "tcp6", Target: point(60), Ceiling: point(60), FPS: point(58), RTT: point(28), Queue: point(1)})
	}
	payload, _ := json.Marshal(r)
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Parse(payload); err != nil {
			b.Fatal(err)
		}
	}
}
func TestWindowLimitAndHistory(t *testing.T) {
	s := openTest(t)
	now := time.Now()
	ctx := context.Background()
	r := example(999)
	r.Schema = 2
	r.State = "sample"
	r.Version = "1.0.2"
	for seq := 1; seq <= 370; seq++ {
		r.Duration = uint32(10000 * seq)
		r.Seq = uint32(seq)
		r.Detail = &Detail{Windows: []Window{{MS: r.Duration, Path: "tcp6", FPS: point(58)}}}
		if err := s.Save(ctx, r, now); err != nil {
			t.Fatal(err)
		}
	}
	d, err := s.Detail(ctx, r.Trace, now)
	if err != nil {
		t.Fatal(err)
	}
	got := d.Viewer.Report.Detail.Windows
	if len(got) != 360 || got[0].MS != 3700000 || got[359].MS != 110000 {
		t.Fatal("incorrect rolling limit")
	}
}

func TestPipelineWindow(t *testing.T) {
	r := example(13)
	r.Role = "host"
	r.Stages = Stages{Login: point(1), Split: point(1450)}
	r.Schema = 2
	r.Version = "1.0.4"
	p := &Pipeline{Method: "dxgi", Accel: "vram", Frames: 10, Changes: 1}
	r.Detail = &Detail{Windows: []Window{{MS: 1000, Path: "tcp6", Pipeline: p}}}
	check := func(ok bool) {
		t.Helper()
		b, _ := json.Marshal(r)
		if _, err := Parse(b); (err == nil) != ok {
			t.Fatalf("pipeline acceptance expected %v: %v", ok, err)
		}
	}
	check(true)
	p.Method = "untrusted"
	check(false)
	p.Method = "gdi"
	p.GrabUS = 10000001
	check(false)
	p.GrabUS = 1
	r.Version = "1.0.3"
	check(true)
	r.Detail.Windows[0].Pipeline = nil
	check(true)
}

func TestGameWindow(t *testing.T) {
	r := example(13)
	r.Role = "host"
	r.Stages = Stages{Login: point(1), Split: point(1450)}
	r.Schema = 2
	r.Version = "1.0.5"
	p := &Pipeline{Method: "dxgi", Accel: "qsv", Frames: 30, Tails: [][]uint32{{0, 3, 4}, {1, 1, 1}, {3, 5, 6}}}
	g := &GameSummary{Target: 60, Budget: 15000, Applied: 12000, Submitted: 55, Decoded: 56}
	r.Detail = &Detail{Windows: []Window{{MS: 1000, Path: "tcp6", Pipeline: p, Game: g}}}
	check := func(ok bool) []byte {
		t.Helper()
		b, _ := json.Marshal(r)
		if _, err := Parse(b); (err == nil) != ok {
			t.Fatalf("expected %v: %v", ok, err)
		}
		return b
	}
	check(true)
	r.Version = "1.0.6"
	b := check(true)
	for _, bad := range []string{`"unknown":5,"budget":1000`, `"budget":2,"budget":15000`, `"budget":null`, `"budget":100001`} {
		if _, err := Parse(bytes.Replace(b, []byte(`"budget":15000`), []byte(bad), 1)); err == nil {
			t.Fatal("invalid game payload accepted")
		}
	}
	p.Tails[0][1] = 10
	check(false)
	p.Tails = nil
	r.Detail.Windows[0].Pipeline = nil
	g.Submitted = 57
	check(false)
	g.Submitted = 56
	check(true)
	r.Version = "1.0.4"
	check(true)
	r.Version = "1.0.5"
	r.Role = "viewer"
	check(false)
	r.Role = "host"
	r.OS = "linux"
	check(true)
}

func TestCrossPlatformWindows107(t *testing.T) {
	r := example(13)
	r.Version = "1.0.7"
	r.Schema = 2
	r.Detail = &Detail{Windows: []Window{{MS: 1000, Path: "tcp6"}}}
	w := &r.Detail.Windows[0]
	check := func(ok bool) {
		t.Helper()
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = Parse(b); (err == nil) != ok {
			t.Fatalf("expected %v: %v", ok, err)
		}
	}
	v := &Playback{Received: 60, Decoded: 59, Submitted: 58, Skipped: 1, Mode: "game"}
	w.Playback = v
	r.Role = "viewer"
	check(true)
	v.Skipped = 2
	check(false)
	v.Skipped = 1
	v.WaitMS = point(0)
	check(true)
	v.WaitMS = nil
	v.Mode = "paced_hw"
	check(true)
	r.Version = "1.0.8"
	v.WaitMS, v.DecodeMS, v.MediaRTT = point(0), point(60000), point(16)
	for _, mode := range []string{"paced_hw", "paced_sw", "limit", "resolution", "standard"} {
		v.Mode = mode
		check(true)
	}
	for _, field := range []**uint32{&v.WaitMS, &v.DecodeMS, &v.MediaRTT} {
		*field = point(60001)
		check(false)
		*field = nil
	}
	out, mixed := "texture", false
	w.Playback = &Playback{Mode: "standard", Output: &out, Late: point(0), Failures: point(0), Mixed: &mixed, WorkMS: point(60000)}
	check(true)
	r.Version = "1.0.9"
	r.Detail.QuicAnswerMS = point(0)
	check(true)
	out = "unknown-device"
	check(false)
	out = "pixels"
	w.Playback.WorkMS = point(60001)
	check(false)
	w.Playback.WorkMS = nil
	r.Detail.ReadyMS = point(r.Duration + 1)
	check(false)
	r.Detail.ReadyMS = nil
	check(true)
	r.Detail.QuicAnswerMS = nil
	w.Playback = v
	r.Version = "1.0.8"
	v.Mode = "untrusted"
	check(false)
	v.Mode = "standard"
	r.Version = "1.0.6"
	check(true)
	r.Version = "1.0.7"
	r.Role = "host"
	check(false)
	w.Playback = nil
	r.Stages = Stages{Login: point(1), Split: point(1450)}
	p := &Pipeline{Method: "wayland", Accel: "vaapi", Frames: 1}
	w.Pipeline = p
	r.OS = "linux"
	check(true)
	r.Version = "1.0.6"
	check(true)
	r.Version = "1.0.7"
	r.OS = "android"
	check(false)
	p.Method = "android"
	p.Accel = "mediacodec"
	check(true)
	p.Accel = "nvenc"
	check(false)
}

func TestMP65BoundedPlaybackWindows(t *testing.T) {
	r := example(65)
	r.Schema = 2
	r.Version = "1.0.9"
	r.Detail = &Detail{QuicAnswerMS: point(0), AuthenticatedMS: point(125), PreparedMS: point(500), ReadyMS: point(800)}
	output, mixed := "mixed", true
	for i := 1; i <= 8; i++ {
		r.Detail.Windows = append(r.Detail.Windows, Window{MS: uint32(i * 400), Path: "quic6", FPS: point(58), Target: point(60),
			Playback: &Playback{Mode: "paced_hw", Received: 600, Decoded: 599, Submitted: 590, Skipped: 9, Output: &output, Mixed: &mixed,
				Late: point(1), Failures: point(0), WorkMS: point(128), WaitMS: point(5), DecodeMS: point(140), MediaRTT: point(78),
				QueueP95: point(4), WorkP95: point(16), SubmitP95: point(2), DisplayResets: point(1),
				InitMS: point(20), ConvertMS: point(8), CallbackMS: point(4), SubmitGapMS: point(300)}})
	}
	b, err := json.Marshal(r)
	if err != nil || len(b) >= MaxBody {
		t.Fatal("invalid sample body", err)
	}
	if _, err := Parse(b); err != nil {
		t.Fatal(err)
	}
	t.Logf("eight playback windows: %d bytes", len(b))
	r.Detail.Windows[0].Playback.QueueP95 = point(3001)
	if bad, _ := json.Marshal(r); bad != nil {
		if _, err := Parse(bad); err == nil {
			t.Fatal("unbounded playback percentile")
		}
	}
	r.Detail.Windows[0].Playback.QueueP95 = point(4)
	for _, bad := range []string{`"mixed":false,"mixed":true`, `"mixed":"true"`, `"mixed":null`, `"unexpected":true`} {
		if _, err := Parse(bytes.Replace(b, []byte(`"mixed":true`), []byte(bad), 1)); err == nil {
			t.Fatalf("unexpected acceptance of %s", bad)
		}
	}
	r.Detail.Windows = append(r.Detail.Windows, r.Detail.Windows[7])
	b, _ = json.Marshal(r)
	if _, err := Parse(b); err == nil {
		t.Fatal("nine windows accepted")
	}
}

func TestVideoSilenceAndSendDelay(t *testing.T) {
	for _, r := range []Report{example(66), exampleHost(66)} {
		r.Version, r.Schema = "1.0.10", 2
		r.Detail = &Detail{Windows: []Window{{MS: 3000, Path: "quic6"}}}
		w := &r.Detail.Windows[0]
		check := func(want bool) {
			b, _ := json.Marshal(r)
			if _, err := Parse(b); (err == nil) != want {
				t.Fatalf("%s, expected accepted=%v: %v", r.Role, want, err)
			}
		}
		w.NoFrameMS = point(250)
		check(r.Role == "viewer")
		w.NoFrameMS = point(3001)
		check(false)
		w.NoFrameMS = nil
		w.PendingMS, w.DequeueMS, w.WriteMS = point(350), point(200), point(0)
		check(r.Role == "host")
		w.WriteMS = point(60001)
		check(false)
		w.WriteMS = nil
		r.Version = "1.0.11"
		check(r.Role == "host")
	}
}

func TestPrivacyHostSnapshots(t *testing.T) {
	ctx, now, s := context.Background(), time.Now(), openTest(t)
	r := exampleHost(88)
	r.Schema = 2
	r.Detail = &Detail{Windows: []Window{}, Privacy: []PrivacyEvent{{100, 1, "on", "component", "missing", 3}, {150, 2, "on", "capture", "ok", 15}}}
	b, _ := json.Marshal(r)
	if _, err := Parse(b); err != nil {
		t.Fatal(err)
	}
	for _, v := range []Report{r, r, example(88)} {
		if err := s.Save(ctx, v, now); err != nil {
			t.Fatal(err)
		}
	}
	q := Query{Filter: Filter{Days: 7, Version: r.Version}, Scope: "privacy", Mode: "1", Stage: "component"}
	p, err := s.Sessions(ctx, q, now)
	if err != nil || len(p.Items) != 1 || !p.Items[0].Paired || len(p.Privacy) != 1 || p.Privacy[0].Count != 1 {
		t.Fatal(p, err)
	}
	q.Stage = "capture"
	if p, err = s.Sessions(ctx, q, now); err != nil || len(p.Items) != 0 {
		t.Fatal(p, err)
	}
	r.Detail.Privacy[0].Stage = "untrusted"
	b, _ = json.Marshal(r)
	if _, err := Parse(b); err == nil {
		t.Fatal("accepted free text")
	}
}

func TestMediaRecoveryDetail(t *testing.T) {
	r := example(4)
	r.Schema = 2
	r.Detail = &Detail{Windows: []Window{}}
	check := func(want bool) {
		t.Helper()
		b, _ := json.Marshal(r)
		if _, err := Parse(b); (err == nil) != want {
			t.Fatalf("media entries %d, expected valid=%v, err=%v", len(r.Detail.Media), want, err)
		}
	}
	check(true)
	for i := 0; i < maxMedia; i++ {
		r.Detail.Media = append(r.Detail.Media, MediaMark{1, uint32(i), 6, "rescue", 0})
	}
	check(true)
	r.Detail.Media[1].Stage = "untrusted"
	check(false)
	r.Detail.Media[1].Stage = "key"
	r.Detail.Media = append(r.Detail.Media, MediaMark{2, 50, 6, "auth", 12})
	check(false)
}

func TestRecoveryFields(t *testing.T) {
	r := example(4)
	r.Schema = 2
	r.Role = "viewer"
	r.Stages.Capture = nil
	r.Stages.Encoded = nil
	r.Detail = &Detail{Windows: []Window{}, End: "read_reset", Reasons: []Reason{{"silent", 33}}, Recovery: &Recovery{Result: "secured", Dials: 2, Elapsed: 2200}}
	check := func(ok bool) {
		t.Helper()
		b, _ := json.Marshal(r)
		if _, e := Parse(b); (e == nil) != ok {
			t.Fatalf("expected valid=%v: %v", ok, e)
		}
	}
	check(true)
	gap := uint32(6200)
	r.Detail.Health = &Health{Receive: &gap, Probes: 2}
	r.Detail.Health.PixelPath = "nvenc444"
	check(false)
	r.Detail.Health.PixelPath = "arbitrary"
	check(false)
	r.Detail.Health.PixelPath = "cuda_read444"
	r.Detail.Health.TrueColor = new(bool)
	r.Detail.Reasons = append(r.Detail.Reasons, Reason{"candidate", 10}, Reason{"quic_idle", 1})
	check(true)
	gap = 60001
	check(false)
	gap = 100
	r.Detail.Health.Encode = &gap
	check(false)
	r.Detail.Health = nil
	r.Detail.Recovery.Dials = 14
	check(true)
	r.Detail.Recovery.Dials = 15
	check(false)
	r.Detail.Recovery.Dials = 2
	r.Detail.End = "raw device data"
	check(false)
	r.Detail.End = ""
	r.Detail.Reasons = append(r.Detail.Reasons, Reason{"silent", 1})
	check(false)
}
