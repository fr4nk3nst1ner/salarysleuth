package main

import (
	"bufio"
	"context"
	"encoding/json"
	"log"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/fr4nk3nst1ner/salarysleuth/jobtracker/internal/trace"
)

const (
	searchPayBudget  = 90 * time.Second
	payTurnWait      = time.Minute
	payTurnPages     = 15              // Then others get a turn.
	refreshPayBudget = 5 * time.Minute // The web server reads the rest over time.
	payEvery         = 4 * time.Minute
	maxKnownPay      = 5000
	backgroundBudget = 45 * time.Second // A visitor's search may be waiting.
	unreadPayRest    = time.Hour        // Before asking for an unread page again.
)

// LinkedIn posts most pay only on each job's own page, one slow request each.
// payTurn lets one search read pages at a time, and knownPay remembers them.
var (
	payTurn      = make(chan struct{}, 1)
	knownPay     = &payMemory{pay: make(map[string]posting)}
	payFromPages = readPostedPay
)

// posting is what a job's own page says.
type posting struct {
	Pay     string
	Details *JobDetails
}

type payMemory struct {
	mu  sync.Mutex
	pay map[string]posting
}

func (m *payMemory) get(link string) (posting, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	pay, ok := m.pay[link]
	return pay, ok
}

func (m *payMemory) put(link string, pay posting) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.pay) >= maxKnownPay {
		m.pay = make(map[string]posting)
	}
	m.pay[link] = pay
}

func needsPay(job Job) bool {
	unknown := job.SalaryRange == "" || job.SalaryRange == noPay // Older versions saved noPay.
	return job.Source == "linkedin" && unknown && !job.PayChecked && job.URL != ""
}

// needsReading is for jobs whose own page may still tell something. Only the
// scan and the background reader have time for those that already show pay.
func needsReading(job Job) bool {
	return needsPay(job) || (job.Source == "linkedin" && !job.DetailsChecked && job.URL != "")
}

// add fills in what the job lacks.
func (p posting) add(job *Job) {
	if needsPay(*job) {
		job.SalaryRange, job.PayChecked = p.Pay, true
	}
	if p.Details != nil {
		job.Details = p.Details
	}
	job.DetailsChecked = true
}

// findPostedPay reports what each job's own page says (no pay if none), as it
// is read, until the budget runs out. allow can stop further page reads.
func findPostedPay(ctx context.Context, jobs []Job, budget time.Duration, allow func() bool, found func(link string, read posting)) {
	var links []string
	for _, job := range jobs {
		if !needsReading(job) {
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
			err = payFromPages(turn, batch, func(link string, pay posting) {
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

func readPostedPay(ctx context.Context, links []string, found func(link string, read posting)) (err error) {
	ctx, span := trace.Start(ctx, trace.Internal, "read posted pay")
	pages, paid := 0, 0
	defer func() {
		span.Set("pay.pages_wanted", len(links))
		span.Set("pay.pages_read", pages)
		span.Set("pay.found", paid)
		if err != nil {
			span.End("stopped early")
		}
		span.End("")
	}()
	command := exec.CommandContext(ctx, findSalarySleuthExecutable(), append(descriptionArgs(), "-nobanner", "-posted-pay")...)
	command.Env = traceEnvironment(ctx)
	command.Stdin = strings.NewReader(strings.Join(links, "\n") + "\n")
	command.Stderr = proxyWarnings{}
	output, err := command.StdoutPipe()
	if err != nil {
		return err
	}
	if err := command.Start(); err != nil {
		return err
	}
	lines := bufio.NewScanner(output)
	lines.Buffer(make([]byte, 4096), 64*1024*1024)
	for lines.Scan() {
		var read struct {
			URL string
			posting
		}
		if json.Unmarshal(lines.Bytes(), &read) == nil && read.URL != "" {
			pages++
			if read.Pay != "" {
				paid++
			}
			found(read.URL, read.posting)
		}
	}
	if err := lines.Err(); err != nil {
		command.Process.Kill() // The child may be blocked writing to the pipe.
		command.Wait()
		return err
	}
	return command.Wait()
}

// payOrder lists the saved jobs that still need pay, most useful first: those
// the page shows by default, then the newest.
func payOrder(jobs []Job) []Job {
	shown := make(map[string]bool)
	for _, job := range alertable(jobs) {
		shown[job.ID] = true
	}
	var waiting []Job
	for _, job := range jobs {
		if needsReading(job) {
			waiting = append(waiting, job)
		}
	}
	sort.SliceStable(waiting, func(i, j int) bool {
		if a, b := shown[waiting[i].ID], shown[waiting[j].ID]; a != b {
			return a
		}
		if a, b := needsPay(waiting[i]), needsPay(waiting[j]); a != b {
			return a
		}
		return waiting[i].FirstSeen.After(waiting[j].FirstSeen)
	})
	return waiting
}

// addPostedPay fills in pay for saved jobs that lack it and returns newJobs
// with the pay found for them.
func addPostedPay(ctx context.Context, store JobStore, newJobs []Job) ([]Job, JobStore) {
	read := make(map[string]posting)
	findPostedPay(ctx, payOrder(store.Jobs), refreshPayBudget, func() bool { return true }, func(link string, pay posting) { read[link] = pay })
	if len(read) == 0 {
		return newJobs, store
	}
	setPostedPay(newJobs, read)
	latest, err := savePostedPay(ctx, read)
	if err != nil {
		log.Printf("Posted pay was not saved: %v", err)
		return newJobs, store
	}
	return newJobs, latest
}

// savePostedPay adds to what is saved now, since reading pages takes minutes.
func savePostedPay(ctx context.Context, read map[string]posting) (latest JobStore, err error) {
	defer storageSpan(ctx, "save posted pay")()
	err = withJobsLocked(func() error {
		if latest, err = readJobStore(); err != nil {
			return err
		}
		setPostedPay(latest.Jobs, read)
		if err := saveJobStore(latest); err != nil {
			return err
		}
		return saveReadyListPay(read)
	})
	return latest, err
}

// withJobsLocked keeps the web server and a separate scan from overwriting each
// other's changes to jobs.json.
func withJobsLocked(change func() error) error {
	folder, err := os.Open(config.DataDir)
	if err != nil {
		return err
	}
	defer folder.Close() // Also releases the lock.
	if err := syscall.Flock(int(folder.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	return change()
}

// payPause is shorter when each request goes out from another address.
func payPause() time.Duration {
	if os.Getenv("SOCKS_PROXY_HOST") != "" {
		return time.Minute
	}
	return payEvery
}

// readPayInBackground works through saved jobs a few pages at a time, because
// LinkedIn soon refuses a long run of requests.
func readPayInBackground(every time.Duration) {
	for {
		time.Sleep(every)
		readSomePay()
	}
}

// payTried notes when the background reader last asked for each page, so that
// pages it can't read don't keep it from the rest. Only that reader uses it.
var payTried = make(map[string]time.Time)

func readSomePay() {
	store, err := readJobStore()
	if err != nil {
		return // The page already reports damaged jobs.
	}
	for link, tried := range payTried {
		if time.Since(tried) >= unreadPayRest {
			delete(payTried, link)
		}
	}
	var waiting []Job
	queue := payOrder(store.Jobs)
	for _, list := range readyLists { // After the main list.
		if ready, _, err := list.read(); err == nil {
			queue = append(queue, payOrder(ready.Jobs)...)
		}
	}
	for _, job := range queue {
		if _, tried := payTried[job.URL]; !tried && len(waiting) < payTurnPages {
			waiting = append(waiting, job)
		}
	}
	if len(waiting) == 0 {
		return
	}
	ctx, span := trace.Start(context.Background(), trace.Internal, "background salary reading")
	defer span.End("")
	for _, job := range waiting {
		payTried[job.URL] = time.Now()
	}
	read := make(map[string]posting)
	findPostedPay(ctx, waiting, backgroundBudget, func() bool { return true }, func(link string, pay posting) { read[link] = pay })
	if len(read) == 0 {
		return
	}
	if _, err := savePostedPay(ctx, read); err != nil {
		log.Printf("Posted pay was not saved: %v", err)
	}
}

func setPostedPay(jobs []Job, read map[string]posting) {
	for i := range jobs {
		if pay, ok := read[jobs[i].URL]; ok && needsReading(jobs[i]) {
			pay.add(&jobs[i])
		}
	}
}

func addKnownPay(jobs []Job) {
	for i := range jobs {
		if pay, ok := knownPay.get(jobs[i].URL); ok && needsReading(jobs[i]) {
			pay.add(&jobs[i])
		}
	}
}
