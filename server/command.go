package main

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

const commandTrigger = "todo"

func getCommand() *model.Command {
	return &model.Command{
		Trigger:          commandTrigger,
		DisplayName:      "Shared Todo",
		Description:      "Shared todo list of the channel.",
		AutoComplete:     true,
		AutoCompleteDesc: "Available commands: list, add, mine, settings, help",
		AutoCompleteHint: "[command]",
		AutocompleteData: getAutocompleteData(),
	}
}

func getAutocompleteData() *model.AutocompleteData {
	todo := model.NewAutocompleteData(commandTrigger, "[command]", "Shared todo list of the channel")

	list := model.NewAutocompleteData("list", "[all]", "List the open todos of this channel; \"all\" adds completed ones")
	list.AddStaticListArgument("", false, []model.AutocompleteListItem{
		{Item: "all", HelpText: "Also list completed todos"},
	})
	todo.AddCommand(list)

	add := model.NewAutocompleteData("add", "[@user] [message]", "Add a todo to this channel, optionally assigned to a member")
	add.AddTextArgument("[@user] message", "[@user] [message]", "")
	todo.AddCommand(add)

	todo.AddCommand(model.NewAutocompleteData("mine", "", "List the open todos assigned to you"))

	settings := model.NewAutocompleteData("settings", "summary [on|off]", "Daily summary of your assigned todos")
	summary := model.NewAutocompleteData("summary", "[on|off]", "Daily summary of your assigned todos")
	summary.AddStaticListArgument("", true, []model.AutocompleteListItem{
		{Item: "on", HelpText: "Get a daily summary"},
		{Item: "off", HelpText: "Do not get a daily summary"},
	})
	settings.AddCommand(summary)
	todo.AddCommand(settings)

	todo.AddCommand(model.NewAutocompleteData("help", "", "Show help"))
	return todo
}

// ExecuteCommand runs /todo in the channel it was typed in. Replies are ephemeral.
func (p *Plugin) ExecuteCommand(_ *plugin.Context, args *model.CommandArgs) (*model.CommandResponse, *model.AppError) {
	runner := &commandRunner{
		api:     p.API,
		service: p.service,
		store:   p.store,
		botID:   p.getBotID(),
		args:    args,
		locale:  p.notifier.locale(args.UserId),
	}
	runner.reply(runner.run())
	return &model.CommandResponse{}, nil
}

type commandRunner struct {
	api     MattermostAPI
	service *Service
	store   *Store
	botID   string
	args    *model.CommandArgs
	locale  string
}

func (c *commandRunner) reply(text string) {
	c.api.SendEphemeralPost(c.args.UserId, &model.Post{
		UserId:    c.botID,
		ChannelId: c.args.ChannelId,
		// Two lists of up to 50 lines each can pass the post size limit.
		Message: fitPost(text),
	})
}

func (c *commandRunner) t(key string, args ...string) string {
	return tr(c.locale, key, args...)
}

// run executes the command and returns the reply text.
func (c *commandRunner) run() string {
	fields := strings.Fields(c.args.Command)
	if len(fields) > 0 {
		fields = fields[1:] // drop "/todo"
	}
	if len(fields) == 0 {
		return c.list(false)
	}
	for i := range fields[:min(len(fields), 3)] {
		fields[i] = strings.ToLower(fields[i]) // subcommands and their keywords, not the message
	}

	var err error
	var text string
	switch fields[0] {
	case "list":
		text = c.list(len(fields) > 1 && fields[1] == "all")
	case "add":
		text, err = c.add(afterWords(c.args.Command, 2))
	case "mine":
		text, err = c.mine()
	case "settings":
		text, err = c.settings(fields[1:])
	case "help":
		text = c.t("cmd.help")
	default:
		text = c.t("cmd.unknown", "command", fields[0]) + "\n\n" + c.t("cmd.help")
	}
	if err != nil {
		return c.errorText(err)
	}
	return text
}

func (c *commandRunner) errorText(err error) string {
	if ae, ok := asAPIError(err); ok {
		return c.t("cmd.error", "error", ae.Message)
	}
	c.api.LogError("The /todo command failed", "command", c.args.Command, "err", err.Error())
	return c.t("cmd.internal")
}

func (c *commandRunner) username(userID string) string {
	user, appErr := c.api.GetUser(userID)
	if appErr != nil {
		return userID
	}
	return user.Username
}

func (c *commandRunner) list(includeDone bool) string {
	resp, err := c.service.List(c.args.UserId, c.args.ChannelId, includeDone)
	if err != nil {
		return c.errorText(err)
	}

	var open, done []string
	for _, t := range resp.Todos {
		if t.IsOpen() {
			var notes []string
			switch t.Status {
			case StatusInProgress:
				notes = append(notes, c.t("cmd.list.in_progress"))
			case StatusBlocked:
				notes = append(notes, c.t("cmd.list.blocked", "reason", shortLine(t.BlockedReason)))
			}
			if t.AssigneeID != "" {
				notes = append(notes, c.t("cmd.list.assignee", "user", c.username(t.AssigneeID)))
			}
			line := shortLine(t.Message)
			if len(notes) > 0 {
				line += " (" + strings.Join(notes, "; ") + ")"
			}
			open = append(open, line)
		} else {
			line := "~~" + shortLine(t.Message) + "~~"
			key := "cmd.list.completed"
			if t.Status == StatusCancelled {
				key = "cmd.list.cancelled"
			}
			if t.CompletedBy != "" {
				line += " (" + c.t(key, "user", c.username(t.CompletedBy)) + ")"
			}
			done = append(done, line)
		}
	}

	var b strings.Builder
	if len(open) == 0 {
		b.WriteString(c.t("cmd.list.empty"))
	} else {
		b.WriteString(c.t("cmd.list.header") + "\n\n" + bulletList(c.locale, open))
	}
	if len(done) > 0 {
		b.WriteString("\n\n" + c.t("cmd.list.done") + "\n\n" + bulletList(c.locale, done))
	}
	return b.String()
}

// afterWords returns s without its first n whitespace-separated words, keeping the rest verbatim.
func afterWords(s string, n int) string {
	rest := strings.TrimLeftFunc(s, unicode.IsSpace)
	for i := 0; i < n && rest != ""; i++ {
		if end := strings.IndexFunc(rest, unicode.IsSpace); end >= 0 {
			rest = strings.TrimLeftFunc(rest[end:], unicode.IsSpace)
		} else {
			rest = ""
		}
	}
	return strings.TrimSpace(rest)
}

// add handles "/todo add [@user] message"; rest is everything after "add", spacing kept.
func (c *commandRunner) add(rest string) (string, error) {
	if rest == "" {
		return c.t("cmd.add.usage"), nil
	}

	req := CreateRequest{Message: rest}
	assigneeName := ""
	if strings.HasPrefix(rest, "@") {
		name := strings.TrimRight(strings.TrimPrefix(strings.Fields(rest)[0], "@"), ".,:;!?")
		user, appErr := c.api.GetUserByUsername(strings.ToLower(name))
		if appErr != nil {
			// Not a user: rather than silently adding an unassigned todo that names somebody,
			// ask again. A todo really starting with "@" can be written with a leading space
			// escaped, e.g. "/todo add \@here ...".
			return c.t("cmd.add.unknown_user", "user", name), nil
		}
		message := afterWords(rest, 1)
		if message == "" {
			return c.t("cmd.add.usage"), nil
		}
		req.AssigneeID = user.Id
		req.Message = message
		assigneeName = user.Username
	}

	if _, err := c.service.Create(c.args.UserId, c.args.ChannelId, req); err != nil {
		return "", err
	}
	if assigneeName != "" {
		return c.t("cmd.add.assigned", "user", assigneeName), nil
	}
	return c.t("cmd.add.done"), nil
}

func (c *commandRunner) mine() (string, error) {
	todos, err := c.service.Assigned(c.args.UserId)
	if err != nil {
		return "", err
	}
	if len(todos) == 0 {
		return c.t("cmd.mine.empty"), nil
	}
	lines := make([]string, 0, len(todos))
	for _, t := range todos {
		lines = append(lines, fmt.Sprintf("%s (%s)", shortLine(t.Message), t.ChannelDisplayName))
	}
	return c.t("cmd.mine.header") + "\n\n" + bulletList(c.locale, lines), nil
}

func (c *commandRunner) settings(args []string) (string, error) {
	if len(args) != 2 || args[0] != "summary" || (args[1] != "on" && args[1] != "off") {
		return c.t("cmd.settings.usage"), nil
	}
	enabled := args[1] == "on"
	if err := c.store.SetReminderEnabled(c.args.UserId, enabled); err != nil {
		return "", err
	}
	if enabled {
		return c.t("cmd.settings.on"), nil
	}
	return c.t("cmd.settings.off"), nil
}
