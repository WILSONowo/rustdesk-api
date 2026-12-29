package diagnostics

import (
	"context"
	"database/sql"
	"encoding/json"
	"sort"
	"strconv"
	"time"
)

// Small, mergeable, ID-free counters. All success denominators use the
// viewer role only. Hosts contribute solely to capture and encoding metrics.
type measure struct {
	N   int64 `json:"count"`
	Sum int64 `json:"sum"`
}

func (m *measure) sample(x *uint32) {
	if x != nil {
		m.N++
		m.Sum += int64(*x)
	}
}
func (m *measure) merge(t measure) { m.N += t.N; m.Sum += t.Sum }

type counters struct {
	Attempts      int64   `json:"attempts"`
	Authenticated int64   `json:"authenticated"`
	Direct        int64   `json:"direct"`
	FinalDirect   int64   `json:"final_direct"`
	Relayed       int64   `json:"relayed"`
	Received      int64   `json:"received"`
	Painted       int64   `json:"painted"`
	Failed        int64   `json:"failed"`
	Errors        int64   `json:"errors"`
	Split         int64   `json:"split"`
	Switched      int64   `json:"switched"`
	Fallback      int64   `json:"fallback"`
	Offers        int64   `json:"offers"`
	Responses     int64   `json:"responses"`
	Probes        int64   `json:"probes"`
	Replies       int64   `json:"replies"`
	Hosts         int64   `json:"hosts"`
	Frame         measure `json:"frame"`
	Waiting       measure `json:"waiting"`
	AfterLogin    measure `json:"after_login"`
	Encode        measure `json:"encode"`
	FPS           measure `json:"fps"`
	RTT           measure `json:"rtt"`
	Jitter        measure `json:"jitter"`
	Loss          measure `json:"loss"`
	Kbps          measure `json:"kbps"`
}

func delta(later, earlier *uint32) *uint32 {
	if later == nil || earlier == nil || *later < *earlier {
		return nil
	}
	d := *later - *earlier
	return &d
}
func (c *counters) add(r *Report) {
	st := r.Stages
	if r.Role == "host" {
		c.Hosts++
		c.Encode.sample(delta(st.Encoded, st.Capture))
		return
	}
	c.Attempts++
	if st.Login != nil {
		c.Authenticated++
		if direct(r.Initial) {
			c.Direct++
		} else if r.Initial != "unknown" {
			c.Relayed++
		}
		if direct(r.Route) {
			c.FinalDirect++
		}
	}
	if st.Received != nil {
		c.Received++
	}
	if st.Painted != nil {
		c.Painted++
	}
	if r.State == "failed" {
		c.Failed++
	}
	if r.Issue != "" {
		c.Errors++
	}
	if st.Split != nil {
		c.Split++
	}
	if r.Switches != 0 {
		c.Switched++
	}
	if r.Fallbacks != 0 {
		c.Fallback++
	}
	c.Offers += int64(r.Offers)
	c.Responses += int64(r.Responses)
	c.Probes += int64(r.Probes)
	c.Replies += int64(r.Replies)
	c.Frame.sample(st.Painted)
	c.Waiting.sample(delta(st.Login, st.Challenge))
	c.AfterLogin.sample(delta(st.Painted, st.Login))
	c.FPS.sample(r.FPS)
	c.RTT.sample(r.RTT)
	c.Jitter.sample(r.Jitter)
	c.Loss.sample(r.Loss)
	c.Kbps.sample(r.Kbps)
}
func (c *counters) merge(m *counters) {
	c.Attempts += m.Attempts
	c.Authenticated += m.Authenticated
	c.Direct += m.Direct
	c.FinalDirect += m.FinalDirect
	c.Relayed += m.Relayed
	c.Received += m.Received
	c.Painted += m.Painted
	c.Failed += m.Failed
	c.Errors += m.Errors
	c.Hosts += m.Hosts
	c.Split += m.Split
	c.Switched += m.Switched
	c.Fallback += m.Fallback
	c.Offers += m.Offers
	c.Responses += m.Responses
	c.Probes += m.Probes
	c.Replies += m.Replies
	c.Frame.merge(m.Frame)
	c.Waiting.merge(m.Waiting)
	c.AfterLogin.merge(m.AfterLogin)
	c.Encode.merge(m.Encode)
	c.FPS.merge(m.FPS)
	c.RTT.merge(m.RTT)
	c.Jitter.merge(m.Jitter)
	c.Loss.merge(m.Loss)
	c.Kbps.merge(m.Kbps)
}

type histogram struct {
	measure
	Bins map[uint32]int64 `json:"bins"`
}

func (h *histogram) add(ms *uint32) {
	if ms == nil {
		return
	}
	h.sample(ms)
	// Round to the nearest 10 ms up to 2 s, then 100 ms up to 10 s,
	// 1 s up to 2 min and 1 min thereafter, bounded at one hour.
	x := min(*ms, uint32(3600000))
	step := uint32(10)
	switch {
	case x > 120000:
		step = 60000
	case x > 10000:
		step = 1000
	case x > 2000:
		step = 100
	}
	h.Bins[((x+step/2)/step)*step]++
}

type Metric struct {
	measure
	P50 *uint32 `json:"p50"`
	P95 *uint32 `json:"p95"`
}

func (h *histogram) metric() Metric {
	keys := make([]uint32, 0, len(h.Bins))
	for k := range h.Bins {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	m := Metric{measure: h.measure}
	var n int64
	for _, k := range keys {
		n += h.Bins[k]
		if m.P50 == nil && n*100 >= h.N*50 {
			m.P50 = &k
		}
		if n*100 >= h.N*95 {
			m.P95 = &k
			break
		}
	}
	return m
}

type breakdown map[string]*counters

func (b breakdown) at(key string) *counters {
	if b[key] == nil {
		b[key] = &counters{}
	}
	return b[key]
}

type cube struct {
	Total  counters
	Groups map[string]breakdown
	Timing map[string]*histogram
}

func newCube() *cube {
	return &cube{Groups: map[string]breakdown{}, Timing: map[string]*histogram{}}
}
func (c *cube) group(axis string) breakdown {
	if c.Groups[axis] == nil {
		c.Groups[axis] = make(breakdown)
	}
	return c.Groups[axis]
}
func (c *cube) hist(k string) *histogram {
	if c.Timing[k] == nil {
		c.Timing[k] = &histogram{Bins: make(map[uint32]int64)}
	}
	return c.Timing[k]
}
func (c *cube) add(r *Report) {
	c.Total.add(r)
	st := r.Stages
	if r.Role == "host" {
		c.group("capture").at(r.Capture).add(r)
		c.group("encoder").at(r.Encoder).add(r)
		c.group("acceleration").at(r.Acceleration).add(r)
		c.hist("encode").add(delta(st.Encoded, st.Capture))
		return
	}
	c.group("initial").at(r.Initial).add(r)
	c.group("route").at(r.Route).add(r)
	c.group("nat").at(strconv.Itoa(r.NAT)).add(r)
	c.group("codec").at(r.Codec).add(r)
	c.group("version").at(r.Version).add(r)
	c.group("os").at(r.OS).add(r)
	if r.Issue != "" {
		c.group("issue").at(r.Issue).add(r)
	}
	for bit, name := range []string{"adaptive", "tcp", "udp", "ipv6", "quic_relay", "backup", "webrtc", "proxy", "disable_udp", "fixed_relay", "force_relay"} {
		if r.Flags&(1<<bit) != 0 {
			c.group("flags").at(name).add(r)
		}
	}
	c.hist("signal").add(delta(st.Signal, st.Offer))
	c.hist("transport").add(st.Transport)
	c.hist("secure").add(delta(st.Secure, st.Transport))
	c.hist("authorization").add(delta(st.Login, st.Challenge))
	c.hist("login").add(st.Login)
	c.hist("receive").add(delta(st.Received, st.Login))
	c.hist("decode").add(delta(st.Decoded, st.Received))
	c.hist("paint").add(delta(st.Painted, st.Decoded))
	c.hist("after_login").add(delta(st.Painted, st.Login))
	c.hist("first_frame").add(st.Painted)
	c.hist("split").add(st.Split)
	if total, waiting := st.Painted, delta(st.Login, st.Challenge); total != nil && waiting != nil {
		c.hist("without_auth").add(delta(total, waiting))
	}
}
func (c *cube) merge(other *cube) {
	c.Total.merge(&other.Total)
	for axis, values := range other.Groups {
		for k, v := range values {
			c.group(axis).at(k).merge(v)
		}
	}
	for k, h := range other.Timing {
		to := c.hist(k)
		to.measure.merge(h.measure)
		for ms, v := range h.Bins {
			to.Bins[ms] += v
		}
	}
}

type Filter struct {
	Days    int    `json:"days"`
	OS      string `json:"os"`
	Version string `json:"version"`
}

func (f Filter) valid() bool {
	return (f.Days == 1 || f.Days == 7 || f.Days == 14 || f.Days == 30 || f.Days == 90) &&
		(f.Version == "" || productVersion.MatchString(f.Version)) && (f.OS == "" || oneOf(f.OS, Platforms...))
}
func (f Filter) match(alias string) (string, []any) {
	var sql string
	var args []any
	if f.Version != "" {
		sql += " AND " + alias + "version=?"
		args = append(args, f.Version)
	}
	if f.OS != "" {
		sql += " AND " + alias + "platform=?"
		args = append(args, f.OS)
	}
	return sql, args
}

type Overview struct {
	Generated int64                `json:"generated"`
	Since     int64                `json:"since"`
	Versions  []string             `json:"versions"`
	Total     counters             `json:"total"`
	Groups    map[string]breakdown `json:"groups"`
	Timing    map[string]Metric    `json:"timing"`
	Trend     breakdown            `json:"trend"`
}

func (s *Store) Summary(ctx context.Context, f Filter, now time.Time) (*Overview, error) {
	if !f.valid() {
		return nil, ErrInvalid
	}
	since := dayStart(now, f.Days)
	s.cacheMu.Lock()
	cachedValue, ok := s.cache[f]
	s.cacheMu.Unlock()
	if ok && cachedValue.until > now.Unix() && cachedValue.summary.Since == since.Unix() {
		return cachedValue.summary, nil
	}
	select {
	case s.readers <- struct{}{}:
		defer func() { <-s.readers }()
	default:
		return nil, ErrBusy
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	sqlFilter, args := f.match("")
	args = append([]any{dayKey(since)}, args...)
	c := newCube()
	trend := make(breakdown)
	for i := 0; i < f.Days; i++ {
		trend.at(dayKey(since.AddDate(0, 0, i)))
	}
	// One WAL snapshot for both sources. Cleanup cannot double-count a row.
	for _, phase := range []struct {
		query   string
		summary bool
	}{
		{"SELECT day,payload FROM aggregates WHERE day>=?", true},
		{"SELECT day,report FROM sessions WHERE day>=?", false},
	} {
		rows, err := tx.QueryContext(ctx, phase.query+sqlFilter, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var day string
			var payload []byte
			if err = rows.Scan(&day, &payload); err != nil {
				rows.Close()
				return nil, err
			}
			if phase.summary {
				var daily cube
				if err = json.Unmarshal(payload, &daily); err != nil {
					rows.Close()
					return nil, err
				}
				c.merge(&daily)
				trend.at(day).merge(&daily.Total)
			} else {
				var r Report
				if err = json.Unmarshal(payload, &r); err != nil {
					rows.Close()
					return nil, err
				}
				c.add(&r)
				trend.at(day).add(&r)
			}
		}
		if err = rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		if err = rows.Close(); err != nil {
			return nil, err
		}
	}
	// Keep all observed releases selectable even when one version is filtered.
	rows, err := tx.QueryContext(ctx, "SELECT version FROM sessions WHERE day>=? UNION SELECT version FROM aggregates WHERE day>=? ORDER BY version", dayKey(since), dayKey(since))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	versions := []string{}
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		versions = append(versions, v)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := &Overview{Generated: now.Unix(), Since: since.Unix(), Versions: versions, Total: c.Total, Groups: c.Groups, Timing: map[string]Metric{}, Trend: trend}
	for k, v := range c.Timing {
		out.Timing[k] = v.metric()
	}
	s.cacheMu.Lock()
	s.cache[f] = cached{until: now.Unix() + 15, summary: out}
	s.cacheMu.Unlock()
	return out, nil
}
