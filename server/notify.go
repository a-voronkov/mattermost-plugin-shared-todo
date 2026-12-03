package main

import (
	"fmt"
	"strings"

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

// quote formats the todo as a markdown quote, with its permalink when there is one.
func (n *Notifier) quote(locale string, todo *Todo) string {
	lines := strings.Split(noMentions(todo.Message), "\n")
	if todo.PostPermalink != "" {
		lines = append(lines, fmt.Sprintf("[%s](%s)", tr(locale, "permalink"), todo.PostPermalink))
	}
	return "> " + strings.Join(lines, "\n> ")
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
	if _, appErr = n.api.CreatePost(&model.Post{UserId: botID, ChannelId: channel.Id, Message: message}); appErr != nil {
		n.api.LogError("Failed to send a direct message", "user_id", userID, "err", appErr.Error())
	}
}

// todoDM sends one of the dm.* messages about a todo to a user, in the user's language.
func (n *Notifier) todoDM(key, recipientID, actorID string, channel *model.Channel, todo *Todo) {
	if recipientID == "" || recipientID == actorID {
		return
	}
	// The message names the channel and quotes the todo: only for people who can still read it
	// (a creator or former assignee may have left a private channel since).
	if !n.api.HasPermissionToChannel(recipientID, channel.Id, model.PermissionReadChannel) {
		return
	}
	locale := n.locale(recipientID)
	n.DM(recipientID, tr(locale, key,
		"actor", n.username(actorID),
		"where", n.where(locale, channel),
		"todo", n.quote(locale, todo),
	))
}

// Assigned tells the assignee that actor assigned them the todo.
func (n *Notifier) Assigned(assigneeID, actorID string, channel *model.Channel, todo *Todo) {
	n.todoDM("dm.assigned", assigneeID, actorID, channel, todo)
}

// Unassigned tells a former assignee that actor took the todo off them.
func (n *Notifier) Unassigned(formerID, actorID string, channel *model.Channel, todo *Todo) {
	n.todoDM("dm.unassigned", formerID, actorID, channel, todo)
}

// Completed tells the creator that actor completed their todo.
func (n *Notifier) Completed(creatorID, actorID string, channel *model.Channel, todo *Todo) {
	n.todoDM("dm.completed", creatorID, actorID, channel, todo)
}

// ThreadReply posts a thread.* message in the thread of the post the todo was created from,
// if the todo asked for it. Thread replies use the server's default language, since the
// readers are everyone in the channel.
func (n *Notifier) ThreadReply(key, actorID string, todo *Todo) {
	if !todo.ReplyToThread || todo.PostID == "" {
		return
	}
	botID := n.botID()
	if botID == "" {
		return
	}
	post, appErr := n.api.GetPost(todo.PostID)
	if appErr != nil {
		n.api.LogWarn("Failed to load the post of a todo for a thread reply", "post_id", todo.PostID, "err", appErr.Error())
		return
	}
	if post.ChannelId != todo.ChannelID {
		// The thread was moved to another channel, with another audience: stay silent there.
		return
	}
	rootID := post.Id
	if post.RootId != "" {
		rootID = post.RootId
	}
	locale := n.defaultLocale()
	// The template writes "@{actor}"; the zero-width space keeps the actor from being mentioned
	// about their own action.
	message := tr(locale, key, "actor", zeroWidthSpace+n.username(actorID), "todo", n.quote(locale, todo))
	if _, appErr = n.api.CreatePost(&model.Post{UserId: botID, ChannelId: post.ChannelId, RootId: rootID, Message: message}); appErr != nil {
		n.api.LogError("Failed to reply in a todo's thread", "post_id", todo.PostID, "err", appErr.Error())
	}
}

func (n *Notifier) defaultLocale() string {
	cfg := n.api.GetConfig()
	if cfg == nil || cfg.LocalizationSettings.DefaultClientLocale == nil {
		return ""
	}
	return *cfg.LocalizationSettings.DefaultClientLocale
}
