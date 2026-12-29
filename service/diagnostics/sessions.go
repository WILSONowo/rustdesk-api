package diagnostics

import (
	"context"
	"encoding/json"
	"time"
)

type Query struct {
	Filter
	Before      int64
	Route       string
	Issue       string
	Scope       string
	Mode, Stage string
}
type Side struct {
	First   int64  `json:"first"`
	Updated int64  `json:"updated"`
	Report  Report `json:"report"`
}
type Session struct {
	Trace  string `json:"trace"`
	Viewer *Side  `json:"viewer"`
	Host   *Side  `json:"host"`
}
type row struct {
	Trace      string  `json:"trace"`
	First      int64   `json:"first"`
	Updated    int64   `json:"updated"`
	Role       string  `json:"role"`
	Paired     bool    `json:"paired"`
	Version    string  `json:"version"`
	OS         string  `json:"os"`
	State      string  `json:"state"`
	Issue      string  `json:"issue"`
	Initial    string  `json:"initial"`
	Route      string  `json:"route"`
	Switches   uint16  `json:"switches"`
	Fallbacks  uint16  `json:"fallbacks"`
	Duration   uint32  `json:"duration_ms"`
	Frame      *uint32 `json:"frame"`
	AfterLogin *uint32 `json:"after_login"`
	RTT        *uint32 `json:"rtt_ms"`
	FPS        *uint32 `json:"fps"`
	Split      bool    `json:"split"`
}
type PrivacyGroup struct {
	Mode   uint8  `json:"mode"`
	Action string `json:"action"`
	Stage  string `json:"stage"`
	Result string `json:"result"`
	Count  int    `json:"count"`
}
type Page struct {
	Privacy []PrivacyGroup `json:"privacy,omitempty"`
	Items   []row          `json:"items"`
	Next    int64          `json:"next"`
}

const pageSize = 30

func (s *Store) Sessions(ctx context.Context, q Query, now time.Time) (Page, error) {
	p := Page{Items: make([]row, 0, pageSize)}
	if !q.Filter.valid() || q.Before < 0 || q.Route != "" && !oneOf(q.Route, Routes...) ||
		!oneOf(q.Issue, Issues...) || !oneOf(q.Scope, "", "issues", "paired", "host", "direct", "relay", "failed", "privacy") || q.Mode != "" && !oneOf(q.Mode, "0", "1", "2") || q.Stage != "" && !oneOf(q.Stage, privacyStages...) {
		return p, ErrInvalid
	}
	// When both roles are present, show a single row using the viewer's
	// version/platform. A host-only trace never inflates success counts.
	cutoff := now.Add(-RawTTL).Unix()
	since := max(dayStart(now, q.Days).Unix(), cutoff+1)
	condition, values := q.Filter.match("a.")
	args := append([]any{cutoff, since}, values...)
	if q.Route != "" {
		condition += " AND a.route=?"
		args = append(args, q.Route)
	}
	if q.Issue != "" {
		condition += " AND a.issue=?"
		args = append(args, q.Issue)
	}
	side := " AND (a.role='viewer' OR b.id IS NULL)"
	switch q.Scope {
	case "privacy":
		// A single host snapshot replaces all previous sequences for the same trace.
		side = " AND a.role='host'"
		const events = "json_each(CAST(a.report AS TEXT),'$.detail.privacy') e"
		where := ""
		if q.Mode != "" {
			where += " AND json_extract(e.value,'$.mode')=CAST(? AS INTEGER)"
			args = append(args, q.Mode)
		}
		if q.Stage != "" {
			where += " AND json_extract(e.value,'$.stage')=?"
			args = append(args, q.Stage)
		}
		if q.Before == 0 {
			groups, err := s.db.QueryContext(ctx, "SELECT json_extract(e.value,'$.mode'),json_extract(e.value,'$.action'),json_extract(e.value,'$.stage'),json_extract(e.value,'$.result'),count(*) FROM sessions a CROSS JOIN "+events+" WHERE a.first_at>=?"+side+condition+where+" GROUP BY 1,2,3,4 ORDER BY 5 DESC", args[1:]...)
			if err != nil {
				return p, err
			}
			for groups.Next() {
				var g PrivacyGroup
				if err := groups.Scan(&g.Mode, &g.Action, &g.Stage, &g.Result, &g.Count); err != nil {
					groups.Close()
					return p, err
				}
				p.Privacy = append(p.Privacy, g)
			}
			groups.Close()
			if err := groups.Err(); err != nil {
				return p, err
			}
		}
		condition += " AND EXISTS(SELECT 1 FROM " + events + " WHERE 1=1" + where + ")"
	case "issues":
		condition += " AND a.issue<>''"
	case "paired":
		condition += " AND b.id IS NOT NULL"
	case "host":
		condition += " AND a.role='host'"
	case "direct":
		condition += " AND a.initial IN ('tcp','tcp4','tcp6','udp4','udp6','quic4','quic6','webrtc4','webrtc6')"
	case "relay":
		condition += " AND a.initial IN ('ws','relay','quic_relay','tls_relay')"
	case "failed":
		condition += " AND a.state='failed'"
	}
	if q.Before != 0 {
		condition += " AND a.id<?"
		args = append(args, q.Before)
	}
	args = append(args, pageSize+1)
	rows, err := s.db.QueryContext(ctx, `SELECT a.id,a.first_at,a.updated,a.report,b.id IS NOT NULL
   FROM sessions AS a LEFT JOIN sessions AS b ON b.trace=a.trace AND b.role<>a.role AND b.first_at>?
   WHERE a.first_at>=?`+side+condition+" ORDER BY a.id DESC LIMIT ?", args...)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	var last int64
	for rows.Next() {
		if len(p.Items) == pageSize {
			p.Next = last
			break
		}
		var data []byte
		var r Report
		var first, updated int64
		var paired bool
		if err = rows.Scan(&last, &first, &updated, &data, &paired); err != nil {
			return p, err
		}
		if err = json.Unmarshal(data, &r); err != nil {
			return p, err
		}
		p.Items = append(p.Items, row{
			Trace: r.Trace, First: first, Updated: updated, Role: r.Role, Paired: paired, Version: r.Version, OS: r.OS,
			State: r.State, Issue: r.Issue, Initial: r.Initial, Route: r.Route, Switches: r.Switches, Fallbacks: r.Fallbacks,
			Duration: r.Duration, Frame: r.Stages.Painted, AfterLogin: delta(r.Stages.Painted, r.Stages.Login),
			RTT: r.RTT, FPS: r.FPS, Split: r.Stages.Split != nil,
		})
	}
	return p, rows.Err()
}

func (s *Store) Detail(ctx context.Context, trace string, now time.Time) (*Session, error) {
	if !ValidTrace(trace) {
		return nil, ErrInvalid
	}
	out := &Session{Trace: trace}
	rows, err := s.db.QueryContext(ctx, "SELECT first_at,updated,report FROM sessions WHERE trace=? AND first_at>?", trace, now.Add(-RawTTL).Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		side := &Side{}
		var body []byte
		if err = rows.Scan(&side.First, &side.Updated, &body); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(body, &side.Report); err != nil {
			return nil, err
		}
		if side.Report.Role == "viewer" {
			out.Viewer = side
		} else {
			out.Host = side
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if out.Host == nil && out.Viewer == nil {
		return nil, nil
	}
	rows.Close()
	for _, side := range []*Side{out.Viewer, out.Host} {
		if side == nil || side.Report.Detail == nil {
			continue
		}
		d := side.Report.Detail
		d.Windows = []Window{}
		rr, e := s.db.QueryContext(ctx, "SELECT payload FROM quality_windows WHERE trace=? AND role=? AND updated>? ORDER BY ms DESC LIMIT 360", trace, side.Report.Role, now.Add(-72*time.Hour).Unix())
		if e != nil {
			return nil, e
		}
		for rr.Next() {
			var b []byte
			var w Window
			if e = rr.Scan(&b); e == nil {
				e = json.Unmarshal(b, &w)
			}
			if e != nil {
				rr.Close()
				return nil, e
			}
			d.Windows = append(d.Windows, w)
		}
		rr.Close()
		if e = rr.Err(); e != nil {
			return nil, e
		}
	}
	return out, nil
}
