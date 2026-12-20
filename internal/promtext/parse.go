// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package promtext

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Family is a parsed metric family.
type Family struct {
	Name    string
	Type    string
	Help    string
	Samples []ParsedSample
}

// ParsedSample is one parsed sample line.
type ParsedSample struct {
	Name   string // full sample name (e.g. x_bucket)
	Labels map[string]string
	Value  float64
}

var (
	metricNameRe = regexp.MustCompile(`^[a-zA-Z_:][a-zA-Z0-9_:]*$`)
	labelNameRe  = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
)

// Parse reads text exposition format 0.0.4 strictly and validates the
// conventions this project follows: every family has HELP and TYPE before its
// samples, families are contiguous, counters end in _total, series are unique,
// and histograms have ascending cumulative buckets ending in +Inf that match
// _count.
func Parse(text string) (map[string]*Family, error) {
	fams := map[string]*Family{}
	var cur *Family
	seen := map[string]bool{} // series identity
	closed := map[string]bool{}
	if text != "" && !strings.HasSuffix(text, "\n") {
		return nil, fmt.Errorf("output must end with a newline")
	}
	for n, line := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		ln := n + 1
		if line == "" {
			return nil, fmt.Errorf("line %d: empty line", ln)
		}
		if strings.HasPrefix(line, "#") {
			parts := strings.SplitN(line, " ", 4)
			if len(parts) < 3 || (parts[1] != "HELP" && parts[1] != "TYPE") {
				continue // plain comment
			}
			name := parts[2]
			if !metricNameRe.MatchString(name) {
				return nil, fmt.Errorf("line %d: bad metric name %q", ln, name)
			}
			f := fams[name]
			if f == nil {
				if cur != nil {
					closed[cur.Name] = true
				}
				if closed[name] {
					return nil, fmt.Errorf("line %d: family %s is not contiguous", ln, name)
				}
				f = &Family{Name: name}
				fams[name] = f
				cur = f
			} else if f != cur {
				return nil, fmt.Errorf("line %d: family %s is not contiguous", ln, name)
			}
			if len(f.Samples) > 0 {
				return nil, fmt.Errorf("line %d: %s after samples of %s", ln, parts[1], name)
			}
			rest := ""
			if len(parts) == 4 {
				rest = parts[3]
			}
			if parts[1] == "HELP" {
				if f.Help != "" {
					return nil, fmt.Errorf("line %d: duplicate HELP for %s", ln, name)
				}
				f.Help = rest
				if f.Help == "" {
					return nil, fmt.Errorf("line %d: empty HELP for %s", ln, name)
				}
				continue
			}
			if f.Type != "" {
				return nil, fmt.Errorf("line %d: duplicate TYPE for %s", ln, name)
			}
			switch rest {
			case "counter", "gauge", "histogram", "summary", "untyped":
			default:
				return nil, fmt.Errorf("line %d: bad type %q", ln, rest)
			}
			f.Type = rest
			if rest == "counter" && !strings.HasSuffix(name, "_total") {
				return nil, fmt.Errorf("line %d: counter %s must end in _total", ln, name)
			}
			continue
		}
		s, err := parseSample(line)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", ln, err)
		}
		if cur == nil || !belongs(cur, s.Name) {
			return nil, fmt.Errorf("line %d: sample %s outside its family", ln, s.Name)
		}
		if cur.Help == "" || cur.Type == "" {
			return nil, fmt.Errorf("line %d: family %s needs HELP and TYPE before samples", ln, cur.Name)
		}
		id := s.Name + "{" + canonical(s.Labels) + "}"
		if seen[id] {
			return nil, fmt.Errorf("line %d: duplicate series %s", ln, id)
		}
		seen[id] = true
		cur.Samples = append(cur.Samples, s)
	}
	for _, f := range fams {
		if f.Type == "" || f.Help == "" {
			return nil, fmt.Errorf("family %s lacks HELP or TYPE", f.Name)
		}
		if f.Type == "histogram" {
			if err := checkHistogram(f); err != nil {
				return nil, err
			}
		}
	}
	return fams, nil
}

func belongs(f *Family, sample string) bool {
	if sample == f.Name {
		return f.Type != "histogram"
	}
	switch f.Type {
	case "histogram":
		return sample == f.Name+"_bucket" || sample == f.Name+"_sum" || sample == f.Name+"_count"
	case "summary":
		return sample == f.Name+"_sum" || sample == f.Name+"_count"
	}
	return false
}

func canonical(l map[string]string) string {
	keys := make([]string, 0, len(l))
	for k := range l {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&b, "%s=%q,", k, l[k])
	}
	return b.String()
}

func parseSample(line string) (ParsedSample, error) {
	s := ParsedSample{Labels: map[string]string{}}
	i := strings.IndexAny(line, "{ ")
	if i <= 0 {
		return s, fmt.Errorf("malformed sample %q", line)
	}
	s.Name = line[:i]
	if !metricNameRe.MatchString(s.Name) {
		return s, fmt.Errorf("bad metric name %q", s.Name)
	}
	rest := line[i:]
	if rest[0] == '{' {
		rest = rest[1:]
		for {
			if strings.HasPrefix(rest, "}") {
				rest = rest[1:]
				break
			}
			eq := strings.IndexByte(rest, '=')
			if eq <= 0 {
				return s, fmt.Errorf("malformed labels in %q", line)
			}
			name := rest[:eq]
			if !labelNameRe.MatchString(name) {
				return s, fmt.Errorf("bad label name %q", name)
			}
			rest = rest[eq+1:]
			if !strings.HasPrefix(rest, `"`) {
				return s, fmt.Errorf("unquoted label value in %q", line)
			}
			rest = rest[1:]
			var val strings.Builder
			closedQ := false
			for j := 0; j < len(rest); j++ {
				c := rest[j]
				if c == '\\' {
					if j+1 >= len(rest) {
						break
					}
					j++
					switch rest[j] {
					case '\\':
						val.WriteByte('\\')
					case '"':
						val.WriteByte('"')
					case 'n':
						val.WriteByte('\n')
					default:
						return s, fmt.Errorf("bad escape in %q", line)
					}
					continue
				}
				if c == '\n' {
					return s, fmt.Errorf("raw newline in label value")
				}
				if c == '"' {
					rest = rest[j+1:]
					closedQ = true
					break
				}
				val.WriteByte(c)
			}
			if !closedQ {
				return s, fmt.Errorf("unterminated label value in %q", line)
			}
			if _, dup := s.Labels[name]; dup {
				return s, fmt.Errorf("duplicate label %q", name)
			}
			s.Labels[name] = val.String()
			if strings.HasPrefix(rest, ",") {
				rest = rest[1:]
			}
		}
	}
	if !strings.HasPrefix(rest, " ") {
		return s, fmt.Errorf("missing value in %q", line)
	}
	fields := strings.Fields(rest)
	if len(fields) < 1 || len(fields) > 2 {
		return s, fmt.Errorf("malformed value in %q", line)
	}
	v, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return s, fmt.Errorf("bad value %q", fields[0])
	}
	if len(fields) == 2 {
		if _, err := strconv.ParseInt(fields[1], 10, 64); err != nil {
			return s, fmt.Errorf("bad timestamp %q", fields[1])
		}
	}
	s.Value = v
	return s, nil
}

func checkHistogram(f *Family) error {
	type series struct {
		les    []float64
		counts []float64
		count  float64
		hasCnt bool
		hasSum bool
	}
	all := map[string]*series{}
	get := func(l map[string]string) *series {
		c := map[string]string{}
		for k, v := range l {
			if k != "le" {
				c[k] = v
			}
		}
		id := canonical(c)
		if all[id] == nil {
			all[id] = &series{}
		}
		return all[id]
	}
	for _, s := range f.Samples {
		sr := get(s.Labels)
		switch s.Name {
		case f.Name + "_bucket":
			le, ok := s.Labels["le"]
			if !ok {
				return fmt.Errorf("%s: bucket without le", f.Name)
			}
			ub, err := strconv.ParseFloat(le, 64)
			if err != nil {
				return fmt.Errorf("%s: bad le %q", f.Name, le)
			}
			sr.les = append(sr.les, ub)
			sr.counts = append(sr.counts, s.Value)
		case f.Name + "_count":
			sr.count, sr.hasCnt = s.Value, true
		case f.Name + "_sum":
			sr.hasSum = true
		}
	}
	for id, sr := range all {
		if !sr.hasCnt || !sr.hasSum || len(sr.les) == 0 {
			return fmt.Errorf("%s{%s}: needs buckets, _sum and _count", f.Name, id)
		}
		for i := 1; i < len(sr.les); i++ {
			if sr.les[i] <= sr.les[i-1] {
				return fmt.Errorf("%s{%s}: le not ascending", f.Name, id)
			}
			if sr.counts[i] < sr.counts[i-1] {
				return fmt.Errorf("%s{%s}: bucket counts not cumulative", f.Name, id)
			}
		}
		if !math.IsInf(sr.les[len(sr.les)-1], 1) {
			return fmt.Errorf("%s{%s}: last bucket must be +Inf", f.Name, id)
		}
		if sr.counts[len(sr.counts)-1] != sr.count {
			return fmt.Errorf("%s{%s}: +Inf bucket %v != _count %v", f.Name, id, sr.counts[len(sr.counts)-1], sr.count)
		}
	}
	return nil
}
