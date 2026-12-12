package cli

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"DevShopChatBoard/internal/board"
	"DevShopChatBoard/internal/mail"
)

func cmdMail(p *project, args []string) error {
	if len(args) == 0 {
		return usagef("mail needs a subcommand: send, list or show")
	}
	sub, rest := args[0], args[1:]
	run := map[string]func(*project, []string) error{
		"send": mailSend,
		"list": mailList,
		"show": mailShow,
	}[sub]
	if run == nil {
		return usagef("unknown mail subcommand %q (want send, list or show)", sub)
	}
	if err := p.needSprint(); err != nil {
		return err
	}
	return run(p, rest)
}

const mailSendSynopsis = `mail send --to <roles> [--cc <roles>] [--thread <ID>] [--subject "..."] --body "..."`

type mailInput struct {
	To      []string `json:"to"`
	Cc      []string `json:"cc"`
	Subject string   `json:"subject"`
	Body    string   `json:"body"`
	Thread  string   `json:"thread"`
}

func mailSend(p *project, args []string) error {
	fs := newFlags(p.env, "mail send", mailSendSynopsis)
	var to, cc csvFlag
	fs.Var(&to, "to", "recipients: roles, user, or team for everyone; repeat or comma-separate")
	fs.Var(&cc, "cc", "roles to copy; repeat or comma-separate")
	subject := fs.String("subject", "", "subject line")
	body := fs.String("body", "", `message text, or "-" to read it from stdin`)
	thread := fs.String("thread", "", "the card ID (or topic) this message is about")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	switch {
	case len(pos) == 1 && *body == "":
		*body = pos[0]
	case len(pos) > 0:
		return usagef("mail send takes the message as --body; put it in quotes")
	}
	if len(to) == 0 {
		return usagef("usage: devshop %s", mailSendSynopsis)
	}
	text := *body
	if text == "-" {
		data, err := io.ReadAll(p.env.Stdin)
		if err != nil {
			return err
		}
		text = string(data)
	}
	m, err := p.sendMail(mailInput{To: to, Cc: cc, Subject: *subject, Body: text, Thread: *thread})
	if err != nil {
		return err
	}
	fmt.Fprintf(p.out(), "Sent %s to %s.\n", m.ID, strings.Join(append(append([]string{}, to...), cc...), ", "))
	return nil
}

func (p *project) sendMail(in mailInput) (*mail.Message, error) {
	if len(in.To) == 0 {
		return nil, usagef("a message needs at least one recipient")
	}
	if err := p.checkRoles("recipient", append(append([]string{}, in.To...), in.Cc...), true); err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Body) == "" {
		return nil, usagef("the message is empty; give it with --body")
	}
	m := &mail.Message{From: p.role, To: in.To, Cc: in.Cc, Subject: strings.TrimSpace(in.Subject), Body: strings.TrimRight(in.Body, "\r\n") + "\n"}
	if t := strings.TrimSpace(in.Thread); t != "" {
		m.Thread = t
		// A thread that names a card is stored as its proper ID.
		if c, err := p.cards.Get(t); err == nil {
			m.Thread = c.ID
			if m.Subject == "" {
				m.Subject = c.ID + ": " + c.Title
			}
		}
	}
	if m.Subject == "" {
		m.Subject = "(no subject)"
	}
	if err := p.mail.Send(m); err != nil {
		return nil, err
	}
	return m, nil
}

const mailListSynopsis = "mail list [--all] [--unread] [--thread T]"

func mailList(p *project, args []string) error {
	fs := newFlags(p.env, "mail list", mailListSynopsis)
	all := fs.Bool("all", false, "every message in the sprint, not just your inbox")
	unread := fs.Bool("unread", false, "only messages you haven't read")
	thread := fs.String("thread", "", "only messages in this thread")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := wantArgs(pos, 0, mailListSynopsis); err != nil {
		return err
	}
	wantThread := strings.TrimSpace(*thread)
	if wantThread != "" {
		if id := board.NormalizeID(p.cfg.Rules.CardPrefix, wantThread); p.cards.Exists(id) {
			wantThread = id
		}
	}

	msgs, err := p.mail.List()
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(p.out(), 0, 0, 2, ' ', 0)
	shown := 0
	for _, m := range msgs {
		mine := m.IsFor(p.role)
		isUnread := mine && !m.IsReadBy(p.role)
		if (!*all && !mine) || (*unread && !isUnread) || (wantThread != "" && m.Thread != wantThread) {
			continue
		}
		if shown == 0 {
			fmt.Fprintln(tw, "\tID\tDATE\tFROM → TO\tSUBJECT")
		}
		shown++
		mark := ""
		if isUnread {
			mark = "*"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s → %s\t%s\n", mark, m.ID, m.At.Format("Jan 02 15:04"), m.From, strings.Join(m.To, ", "), m.Subject)
	}
	if shown == 0 {
		if *all {
			fmt.Fprintln(p.out(), "No messages.")
		} else {
			fmt.Fprintf(p.out(), "No messages for %s.\n", p.role)
		}
		return nil
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	fmt.Fprintln(p.out(), "\n* unread. Read one with: devshop mail show <ID>")
	return nil
}

func mailShow(p *project, args []string) error {
	fs := newFlags(p.env, "mail show", "mail show <ID>")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := wantArgs(pos, 1, "mail show <ID>"); err != nil {
		return err
	}
	m, err := p.mail.Get(pos[0])
	if err != nil {
		return err
	}
	w := p.out()
	fmt.Fprintf(w, "Message: %s\n", m.ID)
	if m.Thread != "" {
		fmt.Fprintf(w, "Thread:  %s\n", m.Thread)
	}
	fmt.Fprintf(w, "From:    %s\n", m.From)
	fmt.Fprintf(w, "To:      %s\n", strings.Join(m.To, ", "))
	if len(m.Cc) > 0 {
		fmt.Fprintf(w, "Cc:      %s\n", strings.Join(m.Cc, ", "))
	}
	fmt.Fprintf(w, "Date:    %s\n", m.At.Format("2006-01-02 15:04 MST"))
	fmt.Fprintf(w, "Subject: %s\n\n", m.Subject)
	fmt.Fprint(w, m.Body)
	if !strings.HasSuffix(m.Body, "\n") {
		fmt.Fprintln(w)
	}
	return p.markRead(m, p.role)
}

func (p *project) markRead(m *mail.Message, role string) error {
	if m.IsFor(role) && m.MarkRead(role) {
		return p.mail.Save(m)
	}
	return nil
}

// unreadCount counts unread messages in the acting role's inbox.
func (p *project) unreadCount() (int, error) {
	msgs, err := p.mail.List()
	if err != nil {
		return 0, err
	}
	n := 0
	for _, m := range msgs {
		if m.IsFor(p.role) && !m.IsReadBy(p.role) {
			n++
		}
	}
	return n, nil
}
