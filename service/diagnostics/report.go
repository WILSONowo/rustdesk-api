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
	"strings"
)

const MaxBody = 32 << 10
const MaxChanges = 16

// Explicit release list bounds the number of daily cohorts. Add new client
// versions here before distribution. Older reports stay readable.
var Versions = []string{"1.0.0", "1.0.1"}
var Platforms = []string{"windows", "linux", "android"}
var Routes = []string{"unknown", "tcp4", "udp4", "udp6", "quic4", "quic6", "webrtc4", "webrtc6", "ws", "relay", "quic_relay", "tls_relay"}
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

type Report struct {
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
	return oneOf(path, "tcp4", "udp4", "udp6", "quic4", "quic6", "webrtc4", "webrtc6")
}

// The default JSON decoder accepts case variants, duplicate keys and null
// substituted for scalar fields. Require the exact wire shape before decoding.
type shape struct {
	fields   map[string]*shape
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
			s.fields[f.Tag.Get("json")] = shapeFor(f.Type)
		}
	case reflect.Slice:
		s.item = shapeFor(t.Elem())
	case reflect.Pointer:
		s.nullable = true
	}
	return s
}

var wireShape = shapeFor(reflect.TypeOf(Report{}))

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
		return err == nil && end == json.Delim('}') && len(seen) == len(s.fields)
	}
	if s.item != nil {
		if tok != json.Delim('[') {
			return false
		}
		for n := 0; d.More(); n++ {
			if n >= MaxChanges || !s.item.check(d) {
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
	if !wireShape.check(d) {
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
	if r.Schema != 1 || !ValidTrace(r.Trace) || r.Seq == 0 || r.Seq > 100000 || r.Duration == 0 ||
		!oneOf(r.Role, "viewer", "host") || !oneOf(r.Version, Versions...) || !oneOf(r.OS, Platforms...) ||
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
