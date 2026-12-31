// Package diagnostics stores only fixed, anonymous RustDeskRev measurements.
// A trace denotes one attempt and is never a device or account identifier.
package diagnostics

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"regexp"
	"strings"
)

const MaxBody = 32 << 10
const MaxChanges = 16

// Version labels group reports. The wire schema determines the allowed fields.
var productVersion = regexp.MustCompile(`^[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3}$`)
var Platforms = []string{"windows", "linux", "android"}
var Routes = []string{"unknown", "tcp4", "tcp6", "tcp", "udp4", "udp6", "quic4", "quic6", "webrtc4", "webrtc6", "ws", "relay", "quic_relay", "tls_relay"}
var Issues = []string{"", "timeout", "authorization", "no_frame", "transport", "canceled", "offline", "handshake", "signal", "reset"}
var States = []string{"connected", "frame", "sample", "ended", "failed"}
var ErrInvalid = errors.New("invalid diagnostic report")

type Stages struct {
	Observed4   *uint32 `json:"observed4"`
	Observed6   *uint32 `json:"observed6"`
	Offer       *uint32 `json:"offer"`
	Probed      *uint32 `json:"probed"`
	Replied     *uint32 `json:"replied"`
	Signal      *uint32 `json:"signal"`
	Transport   *uint32 `json:"transport"`
	Secure      *uint32 `json:"secure"`
	Challenge   *uint32 `json:"challenge"`
	Credentials *uint32 `json:"credentials"`
	Login       *uint32 `json:"login"`
	Capture     *uint32 `json:"capture"`
	Encoded     *uint32 `json:"encoded"`
	Received    *uint32 `json:"received"`
	Decoded     *uint32 `json:"decoded"`
	Submitted   *uint32 `json:"submitted"`
	Painted     *uint32 `json:"painted"`
	Requested   *uint32 `json:"requested"`
	Split       *uint32 `json:"split"`
}

type Change struct {
	MS    uint32 `json:"ms"`
	Path  string `json:"path"`
	Cause string `json:"cause"`
}

// V2 uses only bounded, typed measurements, never interface identifiers.
type Pipeline struct {
	Tails     [][]uint32 `json:"tails_ms,omitempty"`
	Method    string     `json:"method"`
	Accel     string     `json:"accel"`
	Frames    uint32     `json:"frames"`
	Changes   uint32     `json:"changes"`
	GrabUS    uint32     `json:"grab_us"`
	ConvertUS uint32     `json:"convert_us"`
	EncodeUS  uint32     `json:"encode_us"`
}

type GameSummary struct {
	Target    uint32 `json:"target"`
	Budget    uint32 `json:"budget"`
	Applied   uint32 `json:"applied"`
	Output    uint32 `json:"output"`
	Received  uint32 `json:"received"`
	Decoded   uint32 `json:"decoded"`
	Submitted uint32 `json:"submitted"`
	Gap       uint32 `json:"gap"`
	Queue     uint32 `json:"queue"`
	Write     uint32 `json:"write"`
	Reason    uint32 `json:"reason"`
	Skipped   uint32 `json:"skipped"`
	PeakBytes uint32 `json:"peak_bytes"`
	KeyBytes  uint32 `json:"key_bytes"`
}

type Playback struct {
	QueueP95      *uint32 `json:"queue_p95,omitempty"`
	WorkP95       *uint32 `json:"work_p95,omitempty"`
	ConvertP95    *uint32 `json:"convert_p95,omitempty"`
	SubmitP95     *uint32 `json:"submit_p95,omitempty"`
	GapP95        *uint32 `json:"gap_p95,omitempty"`
	DisplayResets *uint32 `json:"display_resets,omitempty"`
	RenderResets  *uint32 `json:"render_resets,omitempty"`
	FormatResets  *uint32 `json:"format_resets,omitempty"`

	InitMS      *uint32 `json:"init_ms,omitempty"`
	WorkMS      *uint32 `json:"work_ms,omitempty"`
	ConvertMS   *uint32 `json:"convert_ms,omitempty"`
	CallbackMS  *uint32 `json:"callback_ms,omitempty"`
	SubmitGapMS *uint32 `json:"submit_gap_ms,omitempty"`
	Late        *uint32 `json:"late,omitempty"`
	NoOutput    *uint32 `json:"no_output,omitempty"`
	Failures    *uint32 `json:"failures,omitempty"`
	Mixed       *bool   `json:"mixed,omitempty"`
	Output      *string `json:"output,omitempty"`
	WaitMS      *uint32 `json:"wait_ms,omitempty"`
	DecodeMS    *uint32 `json:"decode_ms,omitempty"`
	MediaRTT    *uint32 `json:"media_rtt,omitempty"`
	Received    uint32  `json:"received"`
	Decoded     uint32  `json:"decoded"`
	Submitted   uint32  `json:"submitted"`
	Skipped     uint32  `json:"skipped"`
	Mode        string  `json:"mode"`
}

func validPixelPath(role, path string) bool {
	return oneOf(path, "", "420", "software444") ||
		(role == "host" && oneOf(path, "nvenc444", "qsv444", "va444", "avc_adaptive")) ||
		(role == "viewer" && oneOf(path, "cuda_read444", "va_read444", "rext_rejected", "avc_main", "avc_joined"))
}

type Window struct {
	Codec     string       `json:"codec,omitempty"`
	PixelPath string       `json:"pixel_path,omitempty"`
	Playback  *Playback    `json:"playback,omitempty"`
	Game      *GameSummary `json:"game,omitempty"`
	Pipeline  *Pipeline    `json:"pipeline,omitempty"`
	MS        uint32       `json:"ms"`
	Path      string       `json:"path"`
	Target    *uint32      `json:"target"`
	Ceiling   *uint32      `json:"ceiling"`
	Capacity  *uint32      `json:"capacity"`
	Viewers   *uint32      `json:"viewers"`
	FPS       *uint32      `json:"fps"`
	Queue     *uint32      `json:"queue"`
	RTT       *uint32      `json:"rtt"`
	Kbps      *uint32      `json:"kbps"`
	NoFrameMS *uint32      `json:"no_frame_ms,omitempty"`
	DequeueMS *uint32      `json:"dequeue_ms,omitempty"`
	WriteMS   *uint32      `json:"write_ms,omitempty"`
	PendingMS *uint32      `json:"pending_ms,omitempty"`
	MaxGap    *uint32      `json:"max_gap"`
	Stalls    uint32       `json:"stalls"`
	Split     bool         `json:"split"`
}
type PrivacyEvent struct {
	MS     uint32 `json:"ms"`
	Mode   uint8  `json:"mode"`
	Action string `json:"action"`
	Stage  string `json:"stage"`
	Result string `json:"result"`
	Cost   uint32 `json:"cost"`
}

var privacyStages = []string{"request", "permission", "prepare", "activate", "capture", "restore", "driver", "component", "service", "display"}

const maxMedia = 24

var mediaStages = []string{"auth", "ready", "key", "primary_key", "submit", "silent", "quality", "queue", "switch_timeout", "stream_timeout", "transport", "peer_close", "peer_fallback", "fallback", "rescue", "proof", "scheduler", "upload_full", "key_timeout", "fast_retry", "upload_closed", "recheck_timeout", "frame_open", "frame_write", "proof_write", "backup_write", "reconnect", "candidate", "replaced", "quic_idle", "quic_close", "stream_closed", "control_closed", "probe", "probe_ack", "probe_timeout", "relay_slot", "video_refresh"}

type MediaMark struct {
	Attempt uint32 `json:"attempt"`
	MS      uint32 `json:"ms"`
	Family  uint8  `json:"family"`
	Stage   string `json:"stage"`
	Value   uint32 `json:"value"`
}

type Reason struct {
	Stage string `json:"stage"`
	Count uint16 `json:"count"`
}

type Recovery struct {
	Result  string  `json:"result"`
	Dials   uint8   `json:"dials"`
	Elapsed uint32  `json:"elapsed_ms"`
	Frame   *uint32 `json:"frame_ms"`
	Changed *uint32 `json:"changed_ms"`
}

type Health struct {
	PixelPath string  `json:"pixel_path,omitempty"`
	TrueColor *bool   `json:"true_color,omitempty"`
	Control   *uint32 `json:"control_ms"`
	Capture   *uint32 `json:"capture_ms"`
	Encode    *uint32 `json:"encode_ms"`
	EncodeGap *uint32 `json:"encode_gap_ms"`
	Receive   *uint32 `json:"receive_ms"`
	Decode    *uint32 `json:"decode_ms"`
	Submit    *uint32 `json:"submit_ms"`
	Paint     *uint32 `json:"paint_ms"`
	Probes    uint16  `json:"probes"`
}

type Detail struct {
	Health          *Health        `json:"health,omitempty"`
	End             string         `json:"end,omitempty"`
	Reasons         []Reason       `json:"reasons,omitempty"`
	Recovery        *Recovery      `json:"recovery,omitempty"`
	Media           []MediaMark    `json:"media,omitempty"`
	Privacy         []PrivacyEvent `json:"privacy,omitempty"`
	QuicAnswerMS    *uint32        `json:"quic_answer_ms,omitempty"`
	AuthenticatedMS *uint32        `json:"authenticated_ms,omitempty"`
	PreparedMS      *uint32        `json:"prepared_ms,omitempty"`
	ReadyMS         *uint32        `json:"ready_ms,omitempty"`
	Manual          bool           `json:"manual"`
	Requests        uint16         `json:"requests"`
	Prompt          *uint32        `json:"prompt"`
	LastRequest     *uint32        `json:"last_request"`
	SplitEnd        *uint32        `json:"split_end"`
	Ready           *uint32        `json:"ready"`
	Selected        *uint32        `json:"selected"`
	Physical        bool           `json:"physical"`
	Windows         []Window       `json:"windows"`
}

func (r *Report) validDetail() bool {
	d := r.Detail
	if r.Schema == 1 {
		return d == nil
	}
	if r.Schema != 2 || d == nil || d.Windows == nil || len(d.Windows) > 8 {
		return false
	}
	if !oneOf(d.End, "", "read_reset", "read_error", "read_timeout", "read_eof", "local_close", "peer_close", "video_timeout", "control_timeout", "route_write", "fallback_write", "video_write", "control_write") || len(d.Reasons) > 23 {
		return false
	}
	for i, c := range d.Reasons {
		if c.Count == 0 || !oneOf(c.Stage, "silent", "quality", "queue", "switch_timeout", "stream_timeout", "transport", "peer_fallback", "rescue", "upload_full", "key_timeout", "upload_closed", "recheck_timeout", "frame_open", "frame_write", "proof_write", "backup_write", "fallback", "candidate", "replaced", "quic_idle", "quic_close", "stream_closed", "control_closed") {
			return false
		}
		for _, prior := range d.Reasons[:i] {
			if prior.Stage == c.Stage {
				return false
			}
		}
	}
	if h := d.Health; h != nil {
		if !validPixelPath(r.Role, h.PixelPath) {
			return false
		}
		if r.Stages.Login == nil || r.Role == "host" && (h.Receive != nil || h.Decode != nil || h.Submit != nil || h.Paint != nil || h.Probes != 0) ||
			r.Role == "viewer" && (h.Capture != nil || h.Encode != nil || h.EncodeGap != nil) {
			return false
		}
		for _, v := range []*uint32{h.Control, h.Capture, h.Encode, h.EncodeGap, h.Receive, h.Decode, h.Submit, h.Paint} {
			if !within(v, 60000) {
				return false
			}
		}
	}
	if v := d.Recovery; v != nil {
		if r.Role != "viewer" || !oneOf(v.Result, "dial", "secured", "submitted", "cancel", "failed") || v.Dials > 14 || v.Elapsed > 60000 || (v.Changed != nil && *v.Changed > v.Elapsed) || (v.Frame != nil && uint64(*v.Frame) > uint64(r.Duration)+60000) {
			return false
		}
	}
	if len(d.Media) > maxMedia {
		return false
	}
	var previous uint32
	for _, mark := range d.Media {
		if mark.MS < previous || mark.MS > r.Duration || mark.Value > 60000 || !oneOf(mark.Stage, mediaStages...) {
			return false
		}
		switch mark.Family {
		case 0, 4, 6, 10, 11:
		default:
			return false
		}
		previous = mark.MS
	}
	if len(d.Privacy) > 16 || len(d.Privacy) > 0 && r.Role != "host" {
		return false
	}
	for _, e := range d.Privacy {
		if e.Mode > 2 || e.MS > r.Duration || e.Cost > r.Duration-e.MS ||
			!oneOf(e.Action, "on", "off", "restore") || !oneOf(e.Stage, privacyStages...) ||
			!oneOf(e.Result, "pending", "cancelled", "unknown", "ok", "denied", "missing", "timeout", "busy", "unsupported", "failed") {
			return false
		}
	}
	for _, v := range []*uint32{d.Prompt, d.LastRequest, d.SplitEnd, d.Ready, d.Selected} {
		if !within(v, r.Duration) {
			return false
		}
	}
	for _, v := range []*uint32{d.QuicAnswerMS, d.AuthenticatedMS, d.PreparedMS, d.ReadyMS} {
		if v != nil && !within(v, r.Duration) {
			return false
		}
	}
	var last uint32
	for _, w := range d.Windows {
		if !oneOf(w.Codec, "", "vp8", "vp9", "av1", "h264", "h265") || !validPixelPath(r.Role, w.PixelPath) ||
			(w.Playback != nil && !within(w.Playback.NoOutput, 1000000)) {
			return false
		}
		if w.MS <= last || w.MS > r.Duration || !oneOf(w.Path, Routes...) || !within(w.FPS, 1000) || !within(w.RTT, 60000) || !within(w.Kbps, 10000000) || !within(w.Ceiling, 144) || !within(w.Target, 144) || !within(w.Capacity, 10000) || !within(w.Viewers, 65535) || !within(w.Queue, 65535) || !within(w.MaxGap, w.MS) || w.Stalls > w.MS/250 {
			return false
		}
		if w.NoFrameMS != nil && (r.Role != "viewer" || !within(w.NoFrameMS, w.MS)) {
			return false
		}
		for _, n := range []*uint32{w.DequeueMS, w.WriteMS, w.PendingMS} {
			if n != nil && (r.Role != "host" || *n > 60000) {
				return false
			}
		}
		if v := w.Playback; v != nil {
			for _, n := range []*uint32{v.QueueP95, v.WorkP95, v.ConvertP95, v.SubmitP95, v.GapP95} {
				if !within(n, 3000) {
					return false
				}
			}
			if !within(v.DisplayResets, 1000000) || !within(v.RenderResets, 1000000) || !within(v.FormatResets, 1000000) {
				return false
			}
			for _, n := range []*uint32{v.InitMS, v.WorkMS, v.ConvertMS, v.CallbackMS, v.SubmitGapMS} {
				if n != nil && *n > 60000 {
					return false
				}
			}
			if v.Late != nil || v.Failures != nil || v.Output != nil || v.Mixed != nil ||
				v.InitMS != nil || v.WorkMS != nil || v.ConvertMS != nil || v.CallbackMS != nil || v.SubmitGapMS != nil {
				if v.Late == nil || v.Failures == nil || v.Output == nil || v.Mixed == nil || *v.Late > 1000000 || *v.Failures > 1000000 || !oneOf(*v.Output, "unknown", "pixels", "texture", "mixed") {
					return false
				}
			}
			extraMode := oneOf(v.Mode, "paced_hw", "paced_sw", "resolution", "limit")
			if !within(v.WaitMS, 60000) || !within(v.DecodeMS, 60000) || !within(v.MediaRTT, 60000) ||
				r.Role != "viewer" || v.Received > 1000000 || v.Decoded > 1000000 ||
				v.Submitted > v.Decoded || v.Skipped > v.Decoded-v.Submitted ||
				!extraMode && !oneOf(v.Mode, "standard", "pending", "game", "unsupported", "session", "encoder", "timeout", "fallback") {
				return false
			}
		}
		if g := w.Game; g != nil {
			if r.Role != "host" ||
				(g.Target != 15 && g.Target != 30 && g.Target != 45 && g.Target != 60) ||
				g.Budget < 1000 || g.Budget > 32000 || g.Applied > 32000 || (g.Applied != 0 && g.Applied < 1000) ||
				g.Output > 1000000 || g.Received > 1000000 || g.Decoded > 1600 || g.Submitted > g.Decoded ||
				g.Gap > 3000 || g.Queue > 3000 || g.Write > 3000 || g.Reason > 4 {
				return false
			}
		}
		if p := w.Pipeline; p != nil {
			if p.Tails != nil {
				if len(p.Tails) != 3 {
					return false
				}
				for _, t := range p.Tails {
					if len(t) != 3 || t[0] > t[1] || t[1] > t[2] || t[2] > 3000 {
						return false
					}
				}
			}
			supported := r.OS == "windows" && oneOf(p.Method, "dxgi", "gdi") && oneOf(p.Accel, "vram", "nvenc", "qsv", "amf", "hardware", "cpu")
			if r.OS == "linux" {
				supported = oneOf(p.Method, "x11", "wayland") && oneOf(p.Accel, "nvenc", "qsv", "amf", "vaapi", "hardware", "cpu")
			}
			if r.OS == "android" {
				supported = p.Method == "android" && oneOf(p.Accel, "mediacodec", "hardware", "cpu")
			}
			if r.Role != "host" || !supported ||
				p.Frames == 0 || p.Frames > 65535 || p.Changes >= p.Frames ||
				p.GrabUS > 10000000 || p.ConvertUS > 10000000 || p.EncodeUS > 10000000 {
				return false
			}
		}
		last = w.MS
	}
	return true
}

type Report struct {
	Detail       *Detail  `json:"detail,omitempty"`
	Schema       uint8    `json:"schema"`
	Trace        string   `json:"trace"`
	Role         string   `json:"role"`
	Version      string   `json:"version"`
	OS           string   `json:"os"`
	Arch         string   `json:"arch"`
	State        string   `json:"state"`
	Seq          uint32   `json:"seq"`
	Duration     uint32   `json:"duration_ms"`
	Flags        uint16   `json:"flags"`
	NAT          int      `json:"nat"`
	Attempted    uint16   `json:"attempted"`
	Probes       uint16   `json:"probes"`
	Replies      uint16   `json:"replies"`
	Offers       uint16   `json:"offers"`
	Responses    uint16   `json:"responses"`
	Initial      string   `json:"initial"`
	Route        string   `json:"route"`
	Changes      []Change `json:"changes"`
	Switches     uint16   `json:"switches"`
	Fallbacks    uint16   `json:"fallbacks"`
	Codec        string   `json:"codec"`
	Encoder      string   `json:"encoder"`
	Acceleration string   `json:"acceleration"`
	SplitActive  bool     `json:"split_active"`
	Capture      string   `json:"capture"`
	Issue        string   `json:"issue"`
	Stages       Stages   `json:"stages"`
	Samples      uint32   `json:"samples"`
	FPS          *uint32  `json:"fps"`
	Kbps         *uint32  `json:"kbps"`
	RTT          *uint32  `json:"rtt_ms"`
	Jitter       *uint32  `json:"jitter_ms"`
	Loss         *uint32  `json:"loss_permille"`
	Queue        *uint32  `json:"queue_peak"`
}

func oneOf(v string, items ...string) bool {
	for _, i := range items {
		if v == i {
			return true
		}
	}
	return false
}
func ValidTrace(t string) bool {
	if len(t) != 32 || strings.ToLower(t) != t {
		return false
	}
	_, err := hex.DecodeString(t)
	return err == nil
}

func direct(path string) bool {
	return oneOf(path, "tcp4", "tcp6", "tcp", "udp4", "udp6", "quic4", "quic6", "webrtc4", "webrtc6")
}

// The default JSON decoder accepts case variants, duplicate keys and null
// substituted for scalar fields. Require the exact wire shape before decoding.
type shape struct {
	fields   map[string]*shape
	limit    int
	item     *shape
	nullable bool
}

func shapeFor(t reflect.Type) *shape {
	s := &shape{}
	switch t.Kind() {
	case reflect.Struct:
		s.fields = map[string]*shape{}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			s.fields[strings.Split(f.Tag.Get("json"), ",")[0]] = shapeFor(f.Type)
		}
	case reflect.Slice:
		s.limit = MaxChanges
		if t.Elem() == reflect.TypeOf(Reason{}) {
			s.limit = 23
		}
		if t.Elem() == reflect.TypeOf(MediaMark{}) {
			s.limit = maxMedia
		}
		s.item = shapeFor(t.Elem())
	case reflect.Pointer:
		if t.Elem().Kind() == reflect.Struct {
			return shapeFor(t.Elem())
		}
		s.nullable = true
	}
	return s
}

var wireShape = shapeFor(reflect.TypeOf(Report{}))
var legacyShape = func() *shape { s := shapeFor(reflect.TypeOf(Report{})); delete(s.fields, "detail"); return s }()

func (s *shape) check(d *json.Decoder) bool {
	tok, err := d.Token()
	if err != nil {
		return false
	}
	if s.fields != nil {
		if tok != json.Delim('{') {
			return false
		}
		seen := make(map[string]bool, len(s.fields))
		for d.More() {
			name, err := d.Token()
			if err != nil {
				return false
			}
			k, ok := name.(string)
			if !ok || seen[k] || s.fields[k] == nil || !s.fields[k].check(d) {
				return false
			}
			seen[k] = true
		}
		end, err := d.Token()
		required := len(s.fields)
		if s.fields["max_gap"] != nil && s.fields["path"] != nil {
			// Codec remains mandatory on Report; earlier windows have neither field.
			for _, k := range []string{"codec", "pixel_path"} {
				if s.fields[k] != nil && !seen[k] {
					required--
				}
			}
		}
		if s.fields["submitted"] != nil && s.fields["mode"] != nil {
			// Older clients omit newer playback measurements.
			for _, k := range []string{"wait_ms", "decode_ms", "media_rtt", "init_ms", "work_ms", "convert_ms", "callback_ms", "submit_gap_ms", "late", "no_output", "queue_p95", "work_p95", "convert_p95", "submit_p95", "gap_p95", "display_resets", "render_resets", "format_resets", "failures", "mixed", "output"} {
				if s.fields[k] != nil && !seen[k] {
					required--
				}
			}
		}
		for _, k := range []string{"health", "end", "reasons", "recovery", "media", "privacy", "no_frame_ms", "dequeue_ms", "write_ms", "pending_ms", "pipeline", "game", "tails_ms", "playback", "quic_answer_ms", "authenticated_ms", "prepared_ms", "ready_ms"} {
			if s.fields[k] != nil && !seen[k] {
				required--
			}
		}
		return err == nil && end == json.Delim('}') && len(seen) == required
	}
	if s.item != nil {
		if tok != json.Delim('[') {
			return false
		}
		for n := 0; d.More(); n++ {
			if n >= s.limit || !s.item.check(d) {
				return false
			}
		}
		end, err := d.Token()
		return err == nil && end == json.Delim(']')
	}
	_, delim := tok.(json.Delim)
	return !delim && (tok != nil || s.nullable)
}

func Parse(data []byte) (Report, error) {
	var r Report
	if len(data) == 0 || len(data) > MaxBody {
		return r, ErrInvalid
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var version struct {
		Schema uint8 `json:"schema"`
	}
	if json.Unmarshal(data, &version) != nil {
		return r, ErrInvalid
	}
	wire := wireShape
	if version.Schema == 1 {
		wire = legacyShape
	}
	if !wire.check(d) {
		return r, ErrInvalid
	}
	if _, err := d.Token(); err != io.EOF {
		return r, ErrInvalid
	}
	if json.Unmarshal(data, &r) != nil || !r.valid() {
		return Report{}, ErrInvalid
	}
	return r, nil
}

func within(p *uint32, n uint32) bool { return p == nil || *p <= n }
func (r *Report) valid() bool {
	if !r.validDetail() || !ValidTrace(r.Trace) || r.Seq == 0 || r.Seq > 100000 || r.Duration == 0 ||
		!oneOf(r.Role, "viewer", "host") || !productVersion.MatchString(r.Version) || !oneOf(r.OS, Platforms...) ||
		!oneOf(r.Arch, "x86_64", "aarch64") || !oneOf(r.State, States...) ||
		!oneOf(r.Initial, Routes...) || !oneOf(r.Route, Routes...) || !oneOf(r.Issue, Issues...) ||
		!oneOf(r.Codec, "unknown", "vp8", "vp9", "av1", "h264", "h265") ||
		!oneOf(r.Encoder, "unknown", "hardware", "software") ||
		!oneOf(r.Acceleration, "unknown", "vram", "nvenc", "qsv", "amf", "vaapi", "mediacodec", "hardware", "cpu") ||
		!oneOf(r.Capture, "unknown", "dxgi", "gdi", "x11", "wayland", "android") {
		return false
	}
	if r.NAT < 0 || r.NAT > 2 || r.Flags > 2047 || r.Attempted > 31 || r.Replies > r.Probes || r.Responses > r.Offers ||
		r.Samples > 1000000 || !within(r.FPS, 1000) || !within(r.Kbps, 10000000) ||
		!within(r.RTT, 60000) || !within(r.Jitter, 60000) || !within(r.Loss, 1000) || !within(r.Queue, 65535) {
		return false
	}
	s := r.Stages
	if (r.State == "failed") != (s.Login == nil) || (r.Role == "host" && s.Login == nil) ||
		(r.SplitActive && s.Split == nil) || (s.Painted != nil && s.Decoded == nil) ||
		(r.Role == "host" && (s.Painted != nil || s.Decoded != nil || s.Received != nil)) ||
		(r.Role == "viewer" && (s.Encoded != nil || s.Capture != nil)) {
		return false
	}
	for _, ms := range []*uint32{s.Observed4, s.Observed6, s.Offer, s.Probed, s.Replied, s.Signal, s.Transport, s.Secure, s.Challenge, s.Credentials, s.Login, s.Capture, s.Encoded, s.Received, s.Decoded, s.Submitted, s.Painted, s.Requested, s.Split} {
		if !within(ms, r.Duration) {
			return false
		}
	}
	if r.Changes == nil || len(r.Changes) > MaxChanges {
		return false
	}
	if len(r.Changes) == 0 {
		return r.Initial == "unknown" && r.Route == "unknown" && r.Switches == 0
	}
	if r.Changes[0].Path != r.Initial || int(r.Switches)+1 < len(r.Changes) {
		return false
	}
	if len(r.Changes) < MaxChanges && (r.Changes[len(r.Changes)-1].Path != r.Route || int(r.Switches)+1 != len(r.Changes)) {
		return false
	}
	var last uint32
	for _, c := range r.Changes {
		if c.MS < last || c.MS > r.Duration || c.Path == "unknown" || !oneOf(c.Path, Routes...) || !oneOf(c.Cause, "initial", "switch", "fallback", "backup") {
			return false
		}
		last = c.MS
	}
	return true
}
