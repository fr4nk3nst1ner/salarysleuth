package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"html"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"net/url"
	"os"
	"strings"
	"time"
)

const emailTimeout = 30 * time.Second

type emailMessage struct {
	to, subject, text, html, unsubscribe string
}

// errRecipientRefused means the address itself is refused for good.
var errRecipientRefused = errors.New("recipient refused")

// emailSender is replaced in tests.
var emailSender = sendEmail

// siteURL is the address people open the site at, for links in email.
func siteURL() string {
	address := strings.TrimRight(os.Getenv("WEB_SITE_URL"), "/")
	if u, err := url.Parse(address); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return ""
	}
	return address
}

func emailFrom() *mail.Address {
	from, err := mail.ParseAddress(os.Getenv("SMTP_FROM"))
	if err != nil {
		return nil
	}
	return from
}

func emailEnabled() bool {
	return os.Getenv("SMTP_HOST") != "" && emailFrom() != nil && siteURL() != ""
}

// emailAddress accepts one plain address, never a name, a list or a header.
func emailAddress(text string) (string, bool) {
	text = strings.TrimSpace(text)
	parsed, err := mail.ParseAddress(text)
	if err != nil || parsed.Address != text || len(text) > 254 || strings.ContainsAny(text, "\r\n\"<> ") {
		return "", false
	}
	domain := text[strings.LastIndex(text, "@")+1:]
	return text, strings.Contains(domain, ".") && !strings.HasPrefix(domain, "[")
}

func buildEmail(message emailMessage, from *mail.Address, now time.Time) ([]byte, error) {
	var out bytes.Buffer
	header := func(name, value string) {
		fmt.Fprintf(&out, "%s: %s\r\n", name, strings.NewReplacer("\r", "", "\n", "").Replace(value))
	}
	parts := multipart.NewWriter(&out)
	header("From", from.String())
	header("To", message.to)
	header("Subject", mime.QEncoding.Encode("utf-8", message.subject))
	header("Date", now.Format(time.RFC1123Z))
	header("Message-ID", fmt.Sprintf("<%s@%s>", generateEntryID()+generateEntryID(), from.Address[strings.LastIndex(from.Address, "@")+1:]))
	if message.unsubscribe != "" {
		header("List-Unsubscribe", "<"+message.unsubscribe+">")
		header("List-Unsubscribe-Post", "List-Unsubscribe=One-Click")
	}
	header("MIME-Version", "1.0")
	header("Content-Type", `multipart/alternative; boundary="`+parts.Boundary()+`"`)
	out.WriteString("\r\n")
	for _, body := range [][2]string{{"text/plain", message.text}, {"text/html", message.html}} {
		if body[1] == "" {
			continue
		}
		part, err := parts.CreatePart(textproto.MIMEHeader{
			"Content-Type": {body[0] + "; charset=utf-8"}, "Content-Transfer-Encoding": {"quoted-printable"},
		})
		if err != nil {
			return nil, err
		}
		quoted := quotedprintable.NewWriter(part)
		if _, err := quoted.Write([]byte(body[1])); err != nil {
			return nil, err
		}
		if err := quoted.Close(); err != nil {
			return nil, err
		}
	}
	return out.Bytes(), parts.Close()
}

// sendEmail hands a message to the mail service. The connection is always
// encrypted, except to this computer.
func sendEmail(ctx context.Context, message emailMessage) error {
	from := emailFrom()
	if from == nil {
		return errors.New("email is not set up")
	}
	content, err := buildEmail(message, from, time.Now())
	if err != nil {
		return err
	}
	host, port := os.Getenv("SMTP_HOST"), os.Getenv("SMTP_PORT")
	if port == "" {
		port = "587"
	}
	ctx, cancel := context.WithTimeout(ctx, emailTimeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return fmt.Errorf("connect to mail service: %w", err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(emailTimeout))
	settings := &tls.Config{ServerName: host}
	encrypted := port == "465"
	if encrypted {
		conn = tls.Client(conn, settings)
	}
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return fmt.Errorf("start mail session: %w", err)
	}
	defer client.Close()
	if !encrypted {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(settings); err != nil {
				return fmt.Errorf("encrypt mail session: %w", err)
			}
		} else if host != "localhost" && host != "127.0.0.1" {
			return errors.New("the mail service does not offer encryption")
		}
	}
	if username := os.Getenv("SMTP_USERNAME"); username != "" {
		// Never include the reply: some services repeat the sign-in in it.
		if err := client.Auth(smtp.PlainAuth("", username, os.Getenv("SMTP_PASSWORD"), host)); err != nil {
			return errors.New("the mail service refused the sign-in")
		}
	}
	if err := client.Mail(from.Address); err != nil {
		return fmt.Errorf("sender refused: %w", err)
	}
	if err := client.Rcpt(message.to); err != nil {
		var reply *textproto.Error // Its text can hold the address, so leave it out.
		if errors.As(err, &reply) && reply.Code >= 500 {
			return errRecipientRefused
		}
		return errors.New("recipient not accepted for now")
	}
	body, err := client.Data()
	if err != nil {
		return fmt.Errorf("message refused: %w", err)
	}
	if _, err := body.Write(content); err != nil {
		return fmt.Errorf("send message: %w", err)
	}
	if err := body.Close(); err != nil {
		return fmt.Errorf("message refused: %w", err)
	}
	client.Quit() // Accepted already, so a failed goodbye doesn't matter.
	return nil
}

const maxEmailRoles = 30 // Per alert.

type alertRoles struct {
	name, link string
	roles      []role
}

func alertEmail(to, unsubscribe string, alerts []alertRoles) emailMessage {
	total := 0
	for _, alert := range alerts {
		total += len(alert.roles)
	}
	subject := fmt.Sprintf("%d new jobs", total)
	if total == 1 {
		job := alerts[0].roles[0].jobs[0]
		subject = fmt.Sprintf("New job: %s at %s", job.Title, job.Company)
	}
	var text, page strings.Builder
	page.WriteString(`<div style="font-family:Arial,sans-serif;font-size:15px;line-height:1.45;max-width:640px">`)
	for _, alert := range alerts {
		list := siteURL() + "/"
		if alert.link != "" {
			list += "#" + alert.link
		}
		fmt.Fprintf(&text, "%s: %d new\n\n", alert.name, len(alert.roles))
		fmt.Fprintf(&page, `<h2 style="font-size:18px;margin:24px 0 12px">%s: %d new</h2>`, html.EscapeString(alert.name), len(alert.roles))
		for i, r := range alert.roles {
			if i == maxEmailRoles {
				break
			}
			job, place, pay := r.jobs[0], r.jobs[0].Location, ""
			for _, listing := range r.jobs {
				if listing.SalaryRange != "" && listing.SalaryRange != noPay {
					job, pay = listing, listing.SalaryRange
					break
				}
			}
			if len(r.jobs) > 1 {
				place = fmt.Sprintf("%d listings", len(r.jobs))
			}
			details := place
			if pay != "" {
				details = strings.TrimPrefix(details+", "+pay, ", ")
			}
			link := job.URL
			if u, err := url.Parse(link); err != nil || (u.Scheme != "https" && u.Scheme != "http") {
				link = list
			}
			fmt.Fprintf(&text, "%s, %s\n%s\n%s\n\n", job.Title, job.Company, details, link)
			fmt.Fprintf(&page, `<p style="margin:0 0 14px"><a href="%s"><strong>%s</strong></a><br>%s<br><span style="color:#555">%s</span></p>`,
				html.EscapeString(link), html.EscapeString(job.Title), html.EscapeString(job.Company), html.EscapeString(details))
		}
		more := "See this list on the site"
		if extra := len(alert.roles) - maxEmailRoles; extra > 0 {
			more = fmt.Sprintf("See %d more on the site", extra)
		}
		fmt.Fprintf(&text, "%s: %s\n\n", more, list)
		fmt.Fprintf(&page, `<p><a href="%s">%s</a></p>`, html.EscapeString(list), more)
	}
	fmt.Fprintf(&text, "You get this because you set up job alerts at %s\nStop these emails: %s\n", siteURL(), unsubscribe)
	fmt.Fprintf(&page, `<p style="color:#555;font-size:13px;margin-top:28px">You get this because you set up job alerts at <a href="%s">%s</a>. <a href="%s">Stop these emails</a></p></div>`,
		html.EscapeString(siteURL()), html.EscapeString(siteURL()), html.EscapeString(unsubscribe))
	return emailMessage{to: to, subject: subject, text: text.String(), html: page.String(), unsubscribe: unsubscribe}
}
