package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/http/httptest"
	"net/mail"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func emailFixture(t *testing.T) *[]emailMessage {
	t.Helper()
	publicFixture(t)
	t.Setenv("SMTP_HOST", "mail.example.com")
	t.Setenv("SMTP_FROM", "SalarySleuth <jobs@example.com>")
	t.Setenv("WEB_SITE_URL", "https://jobs.example.com/")
	sent := &[]emailMessage{}
	previous := emailSender
	emailSender = func(_ context.Context, message emailMessage) error { *sent = append(*sent, message); return nil }
	t.Cleanup(func() { emailSender = previous })
	return sent
}

func saveJobs(t *testing.T, jobs ...Job) {
	t.Helper()
	data, _ := json.Marshal(JobStore{LastUpdated: time.Now(), Jobs: jobs})
	if err := os.WriteFile(filepath.Join(config.DataDir, "jobs.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
}

func emailCall(v *visitor, method, body string) (int, map[string]interface{}) {
	return v.call(requireAuth(limitWrites(handleEmailAlerts)), method, "/api/alerts/email", body)
}

func confirmAddress(t *testing.T, v *visitor, address string, sent *[]emailMessage) {
	t.Helper()
	if code, reply := emailCall(v, "POST", `{"address":"`+address+`"}`); code != 200 {
		t.Fatal(code, reply)
	}
	code := regexp.MustCompile(`\d{6}`).FindString((*sent)[len(*sent)-1].subject)
	if status, reply := emailCall(v, "POST", `{"code":"`+code+`"}`); status != 200 || reply["address"] != address {
		t.Fatal(status, reply)
	}
}

func TestEmailAlertLifecycle(t *testing.T) {
	sent := emailFixture(t)
	start := time.Now().Add(-10 * 24 * time.Hour)
	job := func(id, title, place, pay string, seen time.Time) Job {
		return Job{ID: id, Company: "Acme", Title: title, Location: place, SalaryRange: pay, URL: "https://example.com/" + id, Source: "lever", FirstSeen: seen, LastSeen: seen}
	}
	old := job("old", "Penetration Tester", "Austin, TX", "$200,000", start)
	saveJobs(t, old)
	member := signedIn("public", "192.0.2.1")
	if code, reply := emailCall(member, "POST", `{"filter":{"place":"Texas","pay":150000}}`); code != 200 || reply["alerts"].([]interface{})[0].(map[string]interface{})["name"] != "Texas, $150k or more" {
		t.Fatal(code, reply)
	}
	if code, _ := emailCall(member, "POST", `{"filter":{"place":"Texas","pay":150000}}`); code != 409 {
		t.Fatal("same alert twice", code)
	}
	day := start.Add(24 * time.Hour)
	next := []Job{old,
		job("a", "Red Team Lead <b>", "Dallas, TX", "$150K - $200K", day),
		job("b", "Red Team Lead <b>", "Austin, Texas", "$150K - $200K", day),
		job("c", "Penetration Tester", "Dallas, TX", "$200,000", day), // An old role in a new city.
		job("d", "Penetration Tester II", "Reno, NV", "$200,000", day),
		job("e", "Penetration Tester III", "Dallas, TX", "$90,000", day)}
	saveJobs(t, next...)
	sendEmailAlerts(day.Add(time.Hour))
	if len(*sent) != 0 {
		t.Fatal("wrote to an address nobody confirmed")
	}
	confirmAddress(t, member, "me@example.com", sent)
	*sent = nil
	sendEmailAlerts(day.Add(10 * time.Minute))
	if len(*sent) != 0 {
		t.Fatal("did not wait for pay to be read")
	}
	// The mail service is down: nothing is lost, and it tries again an hour later.
	working := emailSender
	emailSender = func(context.Context, emailMessage) error { return errors.New("down") }
	sendEmailAlerts(day.Add(time.Hour))
	emailSender = working
	sendEmailAlerts(day.Add(90 * time.Minute))
	if len(*sent) != 0 {
		t.Fatal("retried at once")
	}
	sendEmailAlerts(day.Add(3 * time.Hour))
	if len(*sent) != 1 {
		t.Fatalf("sent %d emails", len(*sent))
	}
	message := (*sent)[0]
	if message.to != "me@example.com" || message.subject != "New job: Red Team Lead <b> at Acme" || !strings.Contains(message.text, "2 listings, $150K - $200K") {
		t.Errorf("%+v", message)
	}
	if strings.Contains(message.html, "<b>") || strings.Contains(message.text, "II") || !strings.Contains(message.text, "https://jobs.example.com/#pay=150000&place=Texas") {
		t.Errorf("wrong contents: %s\n%s", message.text, message.html)
	}
	// Once a day, and only what is new since.
	sendEmailAlerts(day.Add(4 * time.Hour))
	later := day.Add(5 * time.Hour)
	saveJobs(t, append(next, job("f", "Red Team Operator", "Dallas, TX", "$180,000", later))...)
	sendEmailAlerts(later.Add(time.Hour))
	if len(*sent) != 1 {
		t.Fatal("more than one email in a day")
	}
	sendEmailAlerts(later.Add(24 * time.Hour))
	if len(*sent) != 2 || !strings.Contains((*sent)[1].subject, "Red Team Operator") {
		t.Fatalf("next day: %+v", *sent)
	}

	// Stopping needs no sign-in, but opening the link alone changes nothing.
	link := strings.TrimPrefix((*sent)[1].unsubscribe, "https://jobs.example.com")
	stop := func(method, target string) int {
		w := httptest.NewRecorder()
		handleStopEmail(w, httptest.NewRequest(method, target, strings.NewReader("List-Unsubscribe=One-Click")))
		return w.Code
	}
	if stop("GET", link) != 200 || stop("POST", link[:len(link)-1]+"!") != 404 || stop("POST", "/email/stop?u=../users&t="+strings.Repeat("a", 48)) != 404 {
		t.Error("stop link")
	}
	if _, reply := emailCall(member, "GET", ""); reply["address"] != "me@example.com" {
		t.Error("opening the link stopped the emails")
	}
	if stop("POST", link) != 200 || stop("POST", link) != 404 {
		t.Error("stopping by email app")
	}
	if _, reply := emailCall(member, "GET", ""); reply["address"] != "" || len(reply["alerts"].([]interface{})) != 0 {
		t.Error("emails are still on", reply)
	}
}

func TestEmailCodeIsLimited(t *testing.T) {
	sent := emailFixture(t)
	saveJobs(t)
	member := signedIn("public", "192.0.2.1")
	for _, bad := range []string{"", "me", "me@localhost", "Me <me@example.com>", "a@example.com, b@example.com", "me@example.com\\r\\nBcc: x@example.com", "me@[127.0.0.1]"} {
		if code, _ := emailCall(member, "POST", `{"address":"`+bad+`"}`); code != 400 {
			t.Errorf("accepted %q: %d", bad, code)
		}
	}
	emailCall(member, "POST", `{"address":"me@example.com"}`)
	right := regexp.MustCompile(`\d{6}`).FindString((*sent)[0].subject)
	wrong := map[bool]string{true: "111111", false: "000000"}[right == "000000"]
	for i := 0; i < emailCodeTries; i++ {
		if code, _ := emailCall(member, "POST", `{"code":"`+wrong+`"}`); code != 400 {
			t.Fatal(code)
		}
	}
	if code, _ := emailCall(member, "POST", `{"code":"`+right+`"}`); code != 400 {
		t.Error("the code still works after too many tries")
	}
	// Three codes a day to one address, whoever asks.
	emailCall(member, "POST", `{"address":"ME@example.com"}`)
	emailCall(signedIn("invited", "192.0.2.2"), "POST", `{"address":"me@example.com"}`)
	if code, _ := emailCall(signedIn("owner", "192.0.2.3"), "POST", `{"address":"me@example.com"}`); code != 429 || len(*sent) != 3 {
		t.Errorf("an address can be flooded: %d, %d sent", code, len(*sent))
	}
	if code, _ := (&visitor{address: "192.0.2.9"}).call(requireAuth(handleEmailAlerts), "GET", "/api/alerts/email", ""); code != 401 {
		t.Error("open to visitors", code)
	}
	// A new account with an old name starts over.
	created := time.Now().Add(time.Hour)
	writeUsers(t, User{Username: "public", PasswordHash: "x", Role: "user", CreatedAt: created})
	if saved, err := readEmailAlertsUnsafe("public"); err != nil || saved.Pending != "" {
		t.Error("inherited another account's address", saved, err)
	}
	t.Setenv("SMTP_HOST", "")
	if code, _ := emailCall(signedIn("owner", "192.0.2.3"), "GET", ""); code == 200 {
		t.Error("on without a mail service")
	}
}

func TestEmailReachesTheMailService(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	received := make(chan string, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		lines := bufio.NewReader(conn)
		io.WriteString(conn, "220 test\r\n")
		for {
			line, err := lines.ReadString('\n')
			if err != nil {
				return
			}
			switch {
			case strings.HasPrefix(line, "DATA"):
				io.WriteString(conn, "354 go\r\n")
				var body strings.Builder
				for {
					line, err := lines.ReadString('\n')
					if err != nil || line == ".\r\n" {
						break
					}
					body.WriteString(strings.TrimPrefix(line, ".")) // Mail doubles a leading dot.
				}
				received <- body.String()
				io.WriteString(conn, "250 ok\r\n")
			case strings.HasPrefix(line, "QUIT"):
				io.WriteString(conn, "221 bye\r\n")
				return
			default:
				io.WriteString(conn, "250 ok\r\n")
			}
		}
	}()
	host, port, _ := net.SplitHostPort(listener.Addr().String())
	t.Setenv("SMTP_HOST", host)
	t.Setenv("SMTP_PORT", port)
	t.Setenv("SMTP_USERNAME", "")
	t.Setenv("SMTP_FROM", "SalarySleuth <jobs@example.com>")
	text := "Zoë\n" + strings.Repeat("long ", 300) + "\n.\nend"
	err = sendEmail(context.Background(), emailMessage{to: "me@example.com", subject: "Zoë\r\nBcc: x@example.com", text: text, html: "<p>hi</p>", unsubscribe: "https://jobs.example.com/email/stop?u=a&t=b"})
	if err != nil {
		t.Fatal(err)
	}
	message, err := mail.ReadMessage(strings.NewReader(<-received))
	if err != nil {
		t.Fatal(err)
	}
	if message.Header.Get("Bcc") != "" || message.Header.Get("List-Unsubscribe-Post") == "" {
		t.Error(message.Header)
	}
	_, params, _ := mime.ParseMediaType(message.Header.Get("Content-Type"))
	part, err := multipart.NewReader(message.Body, params["boundary"]).NextRawPart()
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(quotedprintable.NewReader(part))
	if strings.ReplaceAll(string(got), "\r\n", "\n") != text {
		t.Errorf("text changed: %.80q", got)
	}
}

// The page and the emails must agree on what a filter matches.
func TestFiltersAgree(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	cfg := getDefaultConfig()
	ago := func(days int) string { return time.Now().AddDate(0, 0, -days).Format(time.DateOnly) }
	jobs := TagJobs([]Job{
		{Posted: ago(7), Title: "Senior Penetration Tester (OSCP)", Company: "Acme", Location: "Remote - US", SalaryRange: "$180,000 - $220,000", Source: "linkedin", Details: &JobDetails{Years: 5, Clearance: "active", Citizen: "citizen", Skills: []string{"Python", "Burp Suite", "C++"}}},
		{Posted: ago(8), Title: "Red Team Operator", Company: "Globex", Location: "New York, NY", SalaryRange: "$90/hr", Source: "greenhouse", Details: &JobDetails{Years: 3, Clearance: "helpful", Visa: "yes"}},
		{Posted: ago(31), Title: "Security Engineer", Company: "Initech", Location: "Austin, Texas, United States", SalaryRange: noPay, Source: "lever", Details: &JobDetails{Clearance: "obtain", Visa: "no"}},
		{Title: "Security Guard", Company: "Umbrella", Location: "Washington, D.C.", Source: "linkedin"},
		{Title: "Junior SOC Analyst", Company: "Hooli", Location: "Spokane, Washington", SalaryRange: "$60K", Source: "ashby"},
		{Title: "Red Team Lead", Company: "東京", Location: "Tokyo, Japan", International: true, Source: "ashby"},
		{Title: "Rocket Engineer", Company: "Orbit", Location: "Austin, TX", Source: "greenhouse", Details: &JobDetails{Citizen: "person"}},
		{Title: "Launch Engineer", Company: "Orbit", Location: "Austin, TX", Source: "greenhouse", Details: &JobDetails{Citizen: "export"}},
	}, cfg)
	open := ListFilter{Visa: "hide"}
	if n := len(jobs); open.matches(jobs[n-2]) || !open.matches(jobs[n-1]) {
		t.Error("only a job closed to visa holders should be hidden, not one that takes an export authorization")
	}
	filters := []ListFilter{{}, {International: true, Excluded: true}, {Text: " ACME "}, {Text: "austin"}, {Text: "東京", International: true},
		{Category: "penetration_testing"}, {Category: "none"}, {Level: "senior"}, {Level: "junior"}, {Certification: "oscp"}, {Source: "lever"},
		{MinPay: 180000}, {MinPay: 200000}, {HasPay: true}, {Remote: true}, {Hide: "senior, ,Red team"}, {Hide: " , "},
		{Days: 7}, {Days: 30}, {Days: 90}, {Days: 10000000}, {MaxYears: 3}, {MaxYears: 5}, {Clearance: "hide"}, {Clearance: "only"}, {Visa: "yes"}, {Visa: "hide"},
		{Skills: "python"}, {Skills: " C++ ,, Burp Suite"}, {Skills: "Python,Go"}, {Skills: "Java"}, {Skills: " , "},
		{Place: "Texas"}, {Place: "tx"}, {Place: "Austin,  TX"}, {Place: "Austin, OR"}, {Place: "Washington"}, {Place: "Washington, DC", Excluded: true},
		{Place: "new york"}, {Place: "D.C.", Excluded: true}, {Place: "Washington DC", Excluded: true}, {Place: "Washington, D.C.", Excluded: true}, {Place: "a,b,c"}, {Place: ", TX"}, {Place: "york"}, {Place: "Tokyo", International: true}}
	var matches [][]bool
	for _, filter := range filters {
		row := []bool{}
		for _, job := range jobs {
			row = append(row, filter.matches(job))
		}
		matches = append(matches, row)
	}
	input, _ := json.Marshal(map[string]interface{}{"jobs": jobs, "filters": filters, "matches": matches, "states": stateCodes})
	command := exec.Command(node, "testdata/filters-agree.cjs")
	command.Stdin = strings.NewReader(string(input))
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
}

func TestFailedEmailsBackOff(t *testing.T) {
	sent := emailFixture(t)
	day := time.Now().Add(-20 * 24 * time.Hour)
	saveJobs(t, Job{ID: "old", Title: "Old", Company: "Acme", Source: "lever", FirstSeen: day.Add(-time.Hour)})
	member := signedIn("public", "192.0.2.1")
	emailCall(member, "POST", `{"filter":{}}`)
	confirmAddress(t, member, "me@example.com", sent)
	saveJobs(t, Job{ID: "new", Title: "New", Company: "Acme", Source: "lever", FirstSeen: day})
	tries := 0
	emailSender = func(context.Context, emailMessage) error { tries++; return errRecipientRefused }
	for hour := 1; hour < 24*10; hour++ {
		sendEmailAlerts(day.Add(time.Duration(hour) * time.Hour))
	}
	saved, _ := readEmailAlertsUnsafe("public")
	if tries != maxEmailRefusals || saved.Address != "" || len(saved.Alerts) != 1 {
		t.Errorf("%d tries, %+v", tries, saved)
	}
	if used := len(publicUsage.counts[allEmails].times); used != 1 { // The code.
		t.Errorf("failed emails used %d of the daily limit", used)
	}
}

func TestEmailAddressesSharingAnInboxShareALimit(t *testing.T) {
	sent := emailFixture(t)
	for i, address := range []string{"some.one@gmail.com", "someone+1@gmail.com", "SomeOne@googlemail.com", "someone+2@gmail.com"} {
		code, _ := emailCall(signedIn("public", "192.0.2.1"), "POST", `{"address":"`+address+`"}`)
		if want := map[bool]int{true: 200, false: 429}[i < 3]; code != want {
			t.Errorf("%s: %d", address, code)
		}
	}
	if len(*sent) != 3 {
		t.Error(len(*sent))
	}
}

func TestStopLinkSurvivesConfirmingAgain(t *testing.T) {
	sent := emailFixture(t)
	member := signedIn("public", "192.0.2.1")
	confirmAddress(t, member, "me@example.com", sent)
	first, _ := readEmailAlertsUnsafe("public")
	confirmAddress(t, member, "me@example.com", sent)
	same, _ := readEmailAlertsUnsafe("public")
	confirmAddress(t, member, "other@example.com", sent)
	other, _ := readEmailAlertsUnsafe("public")
	if first.StopToken == "" || same.StopToken != first.StopToken || other.StopToken == first.StopToken {
		t.Error("stop links")
	}
}

func TestBoardCopyKeepsTheRolesAge(t *testing.T) {
	now := time.Now()
	listing := func(source string, days int) TaggedJob {
		return TaggedJob{Job: Job{ID: source, Company: "Acme", Title: "Red Team Lead", Source: source, FirstSeen: now.AddDate(0, 0, -days), LastSeen: now}}
	}
	kept := dropRepeats([]TaggedJob{listing("linkedin", 2), listing("greenhouse", 1)})
	if len(kept) != 1 || kept[0].Job.Source != "greenhouse" || !kept[0].Job.FirstSeen.Equal(now.AddDate(0, 0, -2)) {
		t.Errorf("%+v", kept)
	}
}
