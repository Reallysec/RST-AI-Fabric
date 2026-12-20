// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"slices"
	"sync"
	"time"
)

// What users of a model have waited lately, for internal/autoscale: the time
// in the gateway's queue and the time to the first token of a stream. Kept in
// memory only, so nothing from before a restart is ever acted on.
//
// The value of a signal is the 75th percentile over the last minute, and it
// needs signalMin requests: a few long prompts among ordinary requests do not
// show, a slow model does.
const (
	signalWindow = time.Minute
	signalMin    = 10
	signalKeep   = 512 // newest samples kept per model and signal
	// signalLate: without a slow request for this long, the pressure is over
	// although the window still holds it. Otherwise a short burst would look
	// like a minute of it.
	signalLate = 15 * time.Second
)

// Signal is the current value of one signal.
type Signal struct {
	P75     time.Duration
	Samples int
	// Valid: there were enough recent requests to say anything.
	Valid bool
	// Over: P75 reaches the limit, and a request has just been that slow.
	Over bool
}

type sample struct {
	at time.Time
	d  time.Duration
}

// Signals holds the samples of all models; the zero value is ready to use.
type Signals struct {
	mu          sync.Mutex
	queue, ttft map[string][]sample // by model id, oldest first
}

// ObserveQueue records that a request waited d for a slot of the model.
func (s *Signals) ObserveQueue(modelID string, d time.Duration, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.queue == nil {
		s.queue = map[string][]sample{}
	}
	s.queue[modelID] = addSample(s.queue[modelID], sample{at, d})
}

// ObserveTTFT records the time to the first token of a stream.
func (s *Signals) ObserveTTFT(modelID string, d time.Duration, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ttft == nil {
		s.ttft = map[string][]sample{}
	}
	s.ttft[modelID] = addSample(s.ttft[modelID], sample{at, d})
}

func addSample(list []sample, x sample) []sample {
	if len(list) >= signalKeep {
		list = slices.Delete(list, 0, len(list)-signalKeep+1)
	}
	return append(list, x)
}

// Queue returns the queue wait from samples after since; limit 0 is never reached.
func (s *Signals) Queue(modelID string, limit time.Duration, since, now time.Time) Signal {
	s.mu.Lock()
	defer s.mu.Unlock()
	return evaluate(s.queue[modelID], limit, since, now)
}

// TTFT returns the time to first token, like Queue.
func (s *Signals) TTFT(modelID string, limit time.Duration, since, now time.Time) Signal {
	s.mu.Lock()
	defer s.mu.Unlock()
	return evaluate(s.ttft[modelID], limit, since, now)
}

func evaluate(list []sample, limit time.Duration, since, now time.Time) Signal {
	if from := now.Add(-signalWindow); since.Before(from) {
		since = from
	}
	var ds []time.Duration
	late := false
	for _, x := range list {
		if !x.at.After(since) {
			continue
		}
		ds = append(ds, x.d)
		late = late || x.d >= limit && now.Sub(x.at) <= signalLate
	}
	if len(ds) < signalMin {
		return Signal{Samples: len(ds)}
	}
	slices.Sort(ds)
	p := ds[(len(ds)*3+3)/4-1] // nearest rank
	return Signal{P75: p, Samples: len(ds), Valid: true, Over: limit > 0 && p >= limit && late}
}
