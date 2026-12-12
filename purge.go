package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"strconv"
	"time"

	"github.com/bwmarrin/discordgo"
)

const purgeUsage = `usage: geki purge --guild <id> --user <id> --older-than <N{d,w,m,y}> [--name <display name>]... [--dry-run]

Deletes every message the user posted on the server before the cutoff, plus the
messages Geki reposted for them through its webhooks (matched by display name).
--user also takes a webhook ID, to delete what that webhook posted (e.g. Gatus).
With --dry-run, lists them without deleting anything.`

// parseAge turns "90d", "2w", "6m" or "1y" into the instant that far before now.
func parseAge(s string, now time.Time) (time.Time, error) {
	if len(s) < 2 {
		return time.Time{}, fmt.Errorf("bad duration %q", s)
	}
	n, err := strconv.Atoi(s[:len(s)-1])
	if err != nil || n <= 0 {
		return time.Time{}, fmt.Errorf("bad duration %q", s)
	}
	switch s[len(s)-1] {
	case 'd':
		return now.AddDate(0, 0, -n), nil
	case 'w':
		return now.AddDate(0, 0, -7*n), nil
	case 'm':
		return now.AddDate(0, -n, 0), nil
	case 'y':
		return now.AddDate(-n, 0, 0), nil
	}
	return time.Time{}, fmt.Errorf("bad duration %q: unit must be d, w, m or y", s)
}

// snowflakeAt is the smallest message ID Discord can assign at t, so
// "before=snowflakeAt(t)" returns only messages older than t.
func snowflakeAt(t time.Time) string {
	return strconv.FormatInt((t.UnixMilli()-1420070400000)<<22, 10)
}

// purgeMatch reports whether m was posted by userID (a user or a webhook), or
// is a repost through one of Geki's webhooks under one of the user's names.
func purgeMatch(m *discordgo.Message, userID string, gekiHooks, names map[string]bool) bool {
	if m.WebhookID != "" {
		return m.WebhookID == userID || gekiHooks[m.WebhookID] && m.Author != nil && names[m.Author.Username]
	}
	return m.Author != nil && m.Author.ID == userID
}

func runPurge(token string, args []string) {
	fs := flag.NewFlagSet("purge", flag.ExitOnError)
	fs.Usage = func() { fmt.Fprintln(os.Stderr, purgeUsage) }
	guildID := fs.String("guild", "", "server ID")
	userID := fs.String("user", "", "user ID")
	age := fs.String("older-than", "", "age cutoff: 90d, 2w, 6m, 1y")
	dryRun := fs.Bool("dry-run", false, "list without deleting")
	names := map[string]bool{}
	fs.Func("name", "extra display name the user's reposts may carry (repeatable)", func(v string) error {
		names[v] = true
		return nil
	})
	fs.Parse(args)
	if *guildID == "" || *userID == "" || *age == "" {
		fs.Usage()
		os.Exit(2)
	}
	cutoff, err := parseAge(*age, time.Now())
	if err != nil {
		log.Fatal(err)
	}

	s, err := discordgo.New("Bot " + token)
	if err != nil {
		log.Fatal(err)
	}

	// Reposts carry the display name at posting time: nickname, global name or
	// username. The current ones are the defaults; --name adds older ones.
	if u, err := s.User(*userID); err == nil {
		names[u.Username] = true
		if u.GlobalName != "" {
			names[u.GlobalName] = true
		}
	} else if wh, werr := s.Webhook(*userID); werr == nil {
		log.Printf("%s is the webhook %q", *userID, wh.Name)
	} else {
		// A deleted webhook's ID is unknown to both lookups but still on its messages.
		log.Printf("%s is neither a user (%v) nor a webhook (%v): only messages carrying that ID will match", *userID, err, werr)
	}
	if mem, err := s.GuildMember(*guildID, *userID); err == nil && mem.Nick != "" {
		names[mem.Nick] = true
	}

	gekiHooks := map[string]bool{}
	if hooks, err := s.GuildWebhooks(*guildID); err == nil {
		for _, h := range hooks {
			if h.Name == webhookName {
				gekiHooks[h.ID] = true
			}
		}
	} else {
		log.Printf("webhooks unreadable (%v): reposts will be skipped", err)
	}

	channels, err := purgeChannels(s, *guildID)
	if err != nil {
		log.Fatal(err)
	}
	nameList := make([]string, 0, len(names))
	for n := range names {
		nameList = append(nameList, n)
	}
	log.Printf("cutoff %s, %d channels/threads, repost names %q, dry-run=%v",
		cutoff.Format("2006-01-02"), len(channels), nameList, *dryRun)

	total, failed := 0, 0
	for i, ch := range channels {
		log.Printf("#%s (%d/%d)", ch.Name, i+1, len(channels))
		found := 0
		archived := ch.ThreadMetadata != nil && ch.ThreadMetadata.Archived
		reopened := false
		before := snowflakeAt(cutoff)
		for {
			msgs, err := s.ChannelMessages(ch.ID, 100, before, "", "")
			if err != nil {
				log.Printf("#%s: skipped (%v)", ch.Name, err) // no access or no text history
				break
			}
			for _, m := range msgs {
				if !purgeMatch(m, *userID, gekiHooks, names) {
					continue
				}
				found++
				kind := "account"
				if m.WebhookID != "" {
					kind = "repost"
				}
				fmt.Printf("#%s\t%s\t%s\t%.80q\n", ch.Name, m.Timestamp.Format("2006-01-02"), kind, m.Content)
				if !*dryRun {
					if archived && !reopened {
						if err := setArchived(s, ch.ID, false); err != nil {
							log.Printf("#%s: unarchive failed: %v", ch.Name, err)
						}
						reopened = true
					}
					if err := s.ChannelMessageDelete(ch.ID, m.ID); err != nil {
						log.Printf("#%s %s: delete failed: %v", ch.Name, m.ID, err)
						failed++
					}
				}
			}
			if len(msgs) < 100 {
				break
			}
			before = msgs[len(msgs)-1].ID
		}
		if reopened {
			if err := setArchived(s, ch.ID, true); err != nil {
				log.Printf("#%s: re-archive failed: %v", ch.Name, err)
			}
		}
		if found > 0 {
			log.Printf("#%s: %d messages", ch.Name, found)
		}
		total += found
	}
	if *dryRun {
		log.Printf("dry run: %d messages would be deleted", total)
	} else {
		log.Printf("done: %d messages deleted, %d failed", total-failed, failed)
	}
}

// setArchived archives or unarchives a thread: Discord refuses deletes in an archived one.
func setArchived(s *discordgo.Session, threadID string, archived bool) error {
	_, err := s.ChannelEditComplex(threadID, &discordgo.ChannelEdit{Archived: &archived})
	return err
}

// purgeChannels lists the guild's channels plus its active and archived threads.
func purgeChannels(s *discordgo.Session, guildID string) ([]*discordgo.Channel, error) {
	chans, err := s.GuildChannels(guildID)
	if err != nil {
		return nil, err
	}
	var out []*discordgo.Channel
	for _, c := range chans {
		if c.Type != discordgo.ChannelTypeGuildCategory && c.Type != discordgo.ChannelTypeGuildForum && c.Type != discordgo.ChannelTypeGuildMedia {
			out = append(out, c)
		}
	}
	if active, err := s.GuildThreadsActive(guildID); err == nil {
		out = append(out, active.Threads...)
	} else {
		log.Printf("active threads unreadable: %v", err)
	}
	for _, c := range chans {
		switch c.Type {
		case discordgo.ChannelTypeGuildText, discordgo.ChannelTypeGuildNews, discordgo.ChannelTypeGuildForum, discordgo.ChannelTypeGuildMedia:
		default:
			continue
		}
		for _, list := range []func(*time.Time) (*discordgo.ThreadsList, error){
			func(b *time.Time) (*discordgo.ThreadsList, error) { return s.ThreadsArchived(c.ID, b, 100) },
			func(b *time.Time) (*discordgo.ThreadsList, error) { return s.ThreadsPrivateArchived(c.ID, b, 100) },
		} {
			var before *time.Time
			for {
				res, err := list(before)
				if err != nil || len(res.Threads) == 0 {
					break // 403 on private threads without Manage Threads: skip them
				}
				out = append(out, res.Threads...)
				last := res.Threads[len(res.Threads)-1].ThreadMetadata
				if !res.HasMore || last == nil {
					break
				}
				ts := last.ArchiveTimestamp
				before = &ts
			}
		}
	}
	return out, nil
}
