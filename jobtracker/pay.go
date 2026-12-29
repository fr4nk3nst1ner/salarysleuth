package main

import (
	"bufio"
	"context"
	"encoding/json"
	"log"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	searchPayBudget  = 90 * time.Second
	payTurnWait      = time.Minute
	payTurnPages     = 15 // Then others get a turn.
	refreshPayBudget = 15 * time.Minute
	maxKnownPay      = 5000
)

// LinkedIn posts most pay only on each job's own page, one slow request each.
// payTurn lets one search read pages at a time, and knownPay remembers them.
var (
	payTurn      = make(chan struct{}, 1)
	knownPay     = &payMemory{pay: make(map[string]string)}
	payFromPages = readPostedPay
)

type payMemory struct {
	mu  sync.Mutex
	pay map[string]string
}

func (m *payMemory) get(link string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	pay, ok := m.pay[link]
	return pay, ok
}

func (m *payMemory) put(link, pay string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.pay) >= maxKnownPay {
		m.pay = make(map[string]string)
	}
	m.pay[link] = pay
}

func needsPay(job Job) bool {
	return job.Source == "linkedin" && job.SalaryRange == "" && !job.PayChecked && job.URL != ""
}

// findPostedPay reports the pay posted for each link ("" if none), as it is
// read, until the budget runs out. allow can stop further page reads.
func findPostedPay(ctx context.Context, jobs []Job, budget time.Duration, allow func() bool, found func(link, pay string)) {
	var links []string
	for _, job := range jobs {
		if !needsPay(job) {
			continue
		}
		if pay, ok := knownPay.get(job.URL); ok {
			found(job.URL, pay)
		} else {
			links = append(links, job.URL)
		}
	}
	if len(links) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, budget+payTurnWait)
	defer cancel()
	for left := budget; len(links) > 0 && left > 0; {
		select {
		case payTurn <- struct{}{}:
		case <-ctx.Done():
			return
		}
		batch := links
		if len(batch) > payTurnPages {
			batch = batch[:payTurnPages]
		}
		links = links[len(batch):]
		started := time.Now()
		turn, done := context.WithTimeout(ctx, left)
		stopped := !allow()
		var err error
		if !stopped {
			err = payFromPages(turn, batch, func(link, pay string) {
				knownPay.put(link, pay)
				found(link, pay)
				if !stopped && !allow() { // Each page read counts.
					stopped = true
					done()
				}
			})
		}
		done()
		<-payTurn
		left -= time.Since(started)
		if stopped || ctx.Err() != nil {
			return
		}
		if err != nil {
			if left > 0 {
				log.Printf("Posted pay: stopped early: %v", err)
			}
			return
		}
	}
}

func readPostedPay(ctx context.Context, links []string, found func(link, pay string)) error {
	command := exec.CommandContext(ctx, findSalarySleuthExecutable(), "-nobanner", "-posted-pay")
	command.Stdin = strings.NewReader(strings.Join(links, "\n") + "\n")
	output, err := command.StdoutPipe()
	if err != nil {
		return err
	}
	if err := command.Start(); err != nil {
		return err
	}
	lines := bufio.NewScanner(output)
	for lines.Scan() {
		var read struct{ URL, Pay string }
		if json.Unmarshal(lines.Bytes(), &read) == nil && read.URL != "" {
			found(read.URL, read.Pay)
		}
	}
	return command.Wait()
}

// addPostedPay fills in pay for saved jobs that lack it, newest first, and
// returns newJobs with the pay found for them.
func addPostedPay(ctx context.Context, store JobStore, newJobs []Job) ([]Job, JobStore) {
	waiting := append([]Job(nil), store.Jobs...)
	sort.SliceStable(waiting, func(i, j int) bool { return waiting[i].FirstSeen.After(waiting[j].FirstSeen) })
	read := make(map[string]string)
	findPostedPay(ctx, waiting, refreshPayBudget, func() bool { return true }, func(link, pay string) { read[link] = pay })
	if len(read) == 0 {
		return newJobs, store
	}
	// Reading takes minutes, so add to what is saved now.
	latest, err := readJobStore()
	if err != nil {
		log.Printf("Posted pay was not saved: %v", err)
		return newJobs, store
	}
	setPostedPay(latest.Jobs, read)
	setPostedPay(newJobs, read)
	if err := saveJobStore(latest); err != nil {
		log.Printf("Posted pay was not saved: %v", err)
		return newJobs, store
	}
	return newJobs, latest
}

func setPostedPay(jobs []Job, read map[string]string) {
	for i := range jobs {
		if pay, ok := read[jobs[i].URL]; ok && needsPay(jobs[i]) {
			jobs[i].SalaryRange, jobs[i].PayChecked = pay, true
		}
	}
}

func addKnownPay(jobs []Job) {
	for i := range jobs {
		if pay, ok := knownPay.get(jobs[i].URL); ok && needsPay(jobs[i]) {
			jobs[i].SalaryRange, jobs[i].PayChecked = pay, true
		}
	}
}
