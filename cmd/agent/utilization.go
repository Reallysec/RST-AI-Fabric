// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package main

import (
	"bufio"
	"context"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// nvidia-smi's utilization.gpu says whether a kernel ran in the last instant.
// With bursty inference (vLLM is either decoding or idle) one reading per
// report jumps between 0 and 100, so the agent samples every 2 s in the
// background and reports the mean of the last minute as well, which the
// console uses for its charts. Reports keep the instantaneous value too.
const (
	utilSampleEvery = 2 * time.Second
	utilWindow      = time.Minute
)

var utilization = &utilSampler{samples: map[int][]utilSample{}}

type utilSample struct {
	at time.Time
	v  float64
}

type utilSampler struct {
	mu      sync.Mutex
	samples map[int][]utilSample // by GPU index, oldest first
}

// run keeps nvidia-smi in loop mode until ctx ends, restarting it if it exits
// (driver reload, nvidia-smi missing for now).
func (s *utilSampler) run(ctx context.Context) {
	for ctx.Err() == nil {
		if cards := amdHost(); len(cards) > 0 {
			s.sampleAMD(ctx, cards, int(30*time.Second/utilSampleEvery)) // then look for GPUs again
			continue
		}
		cmd := exec.CommandContext(ctx, "nvidia-smi", "--query-gpu=index,utilization.gpu",
			"--format=csv,noheader,nounits", "-lms", strconv.Itoa(int(utilSampleEvery/time.Millisecond)))
		out, err := cmd.StdoutPipe()
		if err == nil {
			err = cmd.Start()
		}
		if err == nil {
			sc := bufio.NewScanner(out)
			for sc.Scan() {
				s.add(sc.Text(), time.Now())
			}
			_ = cmd.Wait()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(30 * time.Second):
		}
	}
}

// add records one "index, utilization" line.
func (s *utilSampler) add(line string, now time.Time) {
	idxS, vS, ok := strings.Cut(line, ",")
	if !ok {
		return
	}
	idx, err := strconv.Atoi(strings.TrimSpace(idxS))
	if err != nil {
		return
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(vS), 64)
	if err != nil {
		return // "[N/A]"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.samples[idx] = append(prune(s.samples[idx], now), utilSample{now, v})
}

// avg returns the mean utilization of GPU idx over the last minute.
func (s *utilSampler) avg(idx int, now time.Time) (float64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	xs := prune(s.samples[idx], now)
	s.samples[idx] = xs
	if len(xs) == 0 {
		return 0, false
	}
	sum := 0.0
	for _, x := range xs {
		sum += x.v
	}
	return sum / float64(len(xs)), true
}

func prune(xs []utilSample, now time.Time) []utilSample {
	i := 0
	for i < len(xs) && now.Sub(xs[i].at) > utilWindow {
		i++
	}
	return xs[i:]
}
