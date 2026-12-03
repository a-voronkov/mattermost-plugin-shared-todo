package main

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/mattermost/mattermost/server/public/model"
)

// Notifier sends the bot's direct messages and thread replies. Failures are logged, not
// returned: a notification that cannot be delivered must not undo the change it reports.
type Notifier struct {
	api   MattermostAPI
	botID func() string
}

// NewNotifier creates a Notifier; botID is read on every send because the bot is created on activation.
func NewNotifier(api MattermostAPI, botID func() string) *Notifier {
	return &Notifier{api: api, botID: botID}
}

func (n *Notifier) siteURL() string {
	cfg := n.api.GetConfig()
	if cfg == nil || cfg.ServiceSettings.SiteURL == nil {
		return ""
	}
	return strings.TrimRight(*cfg.ServiceSettings.SiteURL, "/")
}

func (n *Notifier) locale(userID string) string {
	user, appErr := n.api.GetUser(userID)
	if appErr != nil {
		return ""
	}
	return user.Locale
}

func (n *Notifier) username(userID string) string {
	user, appErr := n.api.GetUser(userID)
	if appErr != nil {
		return userID
	}
	return user.Username
}

// permalink returns the link to a post that works for any team, including DMs.
func (n *Notifier) permalink(postID string) string {
	if postID == "" {
		return ""
	}
	return n.siteURL() + "/_redirect/pl/" + postID
}

// noMentions keeps user-written text from mentioning anyone when the bot posts it: a zero-width
// space after "@" breaks Mattermost's mention detection (@user, @channel, @all, @here) while
// the text reads the same. Otherwise every bot post quoting a todo would notify the people it
// names again, and "@channel" in a todo would reach the whole channel through the bot even
// where the author may not use channel mentions.
func noMentions(text string) string {
	return strings.ReplaceAll(text, "@", "@"+zeroWidthSpace)
}

// zeroWidthSpace is invisible in rendered text; written as an escape so it is visible in code.
const zeroWidthSpace = "\u200b"

// quote formats the todo as a markdown quote, with its permalink when there is one, and with
// the reason when withReason is set and the todo is blocked.
func (n *Notifier) quote(locale string, todo *Todo, withReason bool) string {
	lines := strings.Split(noMentions(todo.Message), "\n")
	if withReason && todo.Status == StatusBlocked && todo.BlockedReason != "" {
		lines = append(lines, strings.Split(tr(locale, "blocked.reason", "reason", noMentions(todo.BlockedReason)), "\n")...)
	}
	if todo.PostPermalink != "" {
		lines = append(lines, fmt.Sprintf("[%s](%s)", tr(locale, "permalink"), todo.PostPermalink))
	}
	return "> " + strings.Join(lines, "\n> ")
}

const (
	// maxPostRunes is Mattermost's limit on the message of a post; a longer one is refused.
	maxPostRunes = 16383
	// maxQuotedRunes bounds the quoted todos of one notification, leaving room for its text.
	// One todo always fits (message, blocked reason and link are far shorter).
	maxQuotedRunes = 12000
)

// fitPost cuts text to the post size limit. Messages are built to stay under it; this is the
// last guard, because a post over the limit is refused and the whole message is lost.
func fitPost(text string) string {
	if utf8.RuneCountInString(text) <= maxPostRunes {
		return text
	}
	return string([]rune(text)[:maxPostRunes-1]) + "…"
}

// message fills the text of kind (a dm.* or thread.* key) about todos: the text for one todo,
// or its ".many" variant listing them, as many as fit, and how many more there are.
func (n *Notifier) message(locale, key, actor string, todos []*Todo, args ...string) string {
	quotes := make([]string, 0, len(todos))
	used := 0
	for _, t := range todos {
		q := n.quote(locale, t, strings.HasSuffix(key, "."+noticeBlocked))
		size := utf8.RuneCountInString(q) + 2
		if len(quotes) > 0 && used+size > maxQuotedRunes {
			break
		}
		quotes = append(quotes, q)
		used += size
	}
	text := strings.Join(quotes, "\n\n")
	if more := len(todos) - len(quotes); more > 0 {
		text += "\n\n" + tr(locale, "list.more", "count", strconv.Itoa(more))
	}
	if len(todos) > 1 {
		key += ".many"
	}
	args = append([]string{"actor", actor, "todo", text, "count", strconv.Itoa(len(todos))}, args...)
	return tr(locale, key, args...)
}

// Send delivers the notifications of one request: one direct message per recipient and kind,
// one reply per thread and kind.
func (n *Notifier) Send(actorID string, channel *model.Channel, notices *notices) {
	for _, g := range notices.dms {
		n.todoDM("dm."+g.kind, g.key, actorID, channel, g.todos)
	}
	// Thread notices are collected per post; todos made from different posts of one thread
	// share its reply, so regroup them by root post.
	roots := map[string]string{}
	byRoot := newNotices()
	for _, g := range notices.threads {
		root, known := roots[g.key]
		if !known {
			root = n.threadRoot(g.key, channel.Id)
			roots[g.key] = root
		}
		if root == "" {
			continue
		}
		for _, t := range g.todos {
			byRoot.add(&byRoot.threads, "thread", root, g.kind, t)
		}
	}
	for _, g := range byRoot.threads {
		n.threadReply("thread."+g.kind, actorID, channel.Id, g.key, g.todos)
	}
}

// threadRoot returns the root post of the thread the post is in, or "" when nothing should be
// posted there.
func (n *Notifier) threadRoot(postID, channelID string) string {
	post, appErr := n.api.GetPost(postID)
	if appErr != nil {
		n.api.LogWarn("Failed to load the post of a todo for a thread reply", "post_id", postID, "err", appErr.Error())
		return ""
	}
	if post.ChannelId != channelID {
		// The thread was moved to another channel, with another audience: stay silent there.
		return ""
	}
	if post.RootId != "" {
		return post.RootId
	}
	return post.Id
}

// where describes the channel from the point of view of a reader with the given locale.
func (n *Notifier) where(locale string, channel *model.Channel) string {
	switch channel.Type {
	case model.ChannelTypeDirect:
		return tr(locale, "where.dm")
	case model.ChannelTypeGroup:
		return tr(locale, "where.gm")
	}
	link := ""
	if team, appErr := n.api.GetTeam(channel.TeamId); appErr == nil {
		link = fmt.Sprintf("%s/%s/channels/%s", n.siteURL(), team.Name, channel.Name)
	}
	return tr(locale, "where.channel", "channel", channel.Name, "link", link)
}

// DM sends a direct message from the bot to the user.
func (n *Notifier) DM(userID, message string) {
	botID := n.botID()
	if botID == "" || userID == "" || userID == botID {
		return
	}
	channel, appErr := n.api.GetDirectChannel(userID, botID)
	if appErr != nil {
		n.api.LogError("Failed to get the bot's direct channel", "user_id", userID, "err", appErr.Error())
		return
	}
	if _, appErr = n.api.CreatePost(&model.Post{UserId: botID, ChannelId: channel.Id, Message: fitPost(message)}); appErr != nil {
		n.api.LogError("Failed to send a direct message", "user_id", userID, "err", appErr.Error())
	}
}

// todoDM sends one of the dm.* messages about todos to a user, in the user's language.
func (n *Notifier) todoDM(key, recipientID, actorID string, channel *model.Channel, todos []*Todo) {
	if recipientID == "" || recipientID == actorID || len(todos) == 0 {
		return
	}
	// The message names the channel and quotes the todos: only for people who can still read
	// it (a creator or former assignee may have left a private channel since).
	if !n.api.HasPermissionToChannel(recipientID, channel.Id, model.PermissionReadChannel) {
		return
	}
	locale := n.locale(recipientID)
	n.DM(recipientID, n.message(locale, key, n.username(actorID), todos, "where", n.where(locale, channel)))
}

// threadReply posts a thread.* message about todos in the thread with the given root post.
// Thread replies use the server's default language, since the readers are everyone in the
// channel.
func (n *Notifier) threadReply(key, actorID, channelID, rootID string, todos []*Todo) {
	botID := n.botID()
	if botID == "" || len(todos) == 0 {
		return
	}
	locale := n.defaultLocale()
	// The template writes "@{actor}"; the zero-width space keeps the actor from being mentioned
	// about their own action.
	message := n.message(locale, key, zeroWidthSpace+n.username(actorID), todos)
	if _, appErr := n.api.CreatePost(&model.Post{UserId: botID, ChannelId: channelID, RootId: rootID, Message: fitPost(message)}); appErr != nil {
		n.api.LogError("Failed to reply in a todo's thread", "root_id", rootID, "err", appErr.Error())
	}
}

func (n *Notifier) defaultLocale() string {
	cfg := n.api.GetConfig()
	if cfg == nil || cfg.LocalizationSettings.DefaultClientLocale == nil {
		return ""
	}
	return *cfg.LocalizationSettings.DefaultClientLocale
}
