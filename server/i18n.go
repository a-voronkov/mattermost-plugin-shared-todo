package main

import (
	"strings"
)

// Server-side texts (bot messages and slash command replies) in English and Russian.
// Placeholders are written as {name} and filled by tr.
var translations = map[string]map[string]string{
	"en": {
		"where.channel": "in [~{channel}]({link})",
		"where.dm":      "in your direct messages",
		"where.gm":      "in a group message",

		"dm.assigned":        "@{actor} assigned you a todo {where}:\n{todo}",
		"dm.assigned.many":   "@{actor} assigned you {count} todos {where}:\n{todo}",
		"dm.unassigned":      "@{actor} took a todo off you {where}:\n{todo}",
		"dm.unassigned.many": "@{actor} took {count} todos off you {where}:\n{todo}",
		"dm.completed":       "@{actor} completed a todo you created {where}:\n{todo}",
		"dm.completed.many":  "@{actor} completed {count} todos you created {where}:\n{todo}",
		"dm.cancelled":       "@{actor} cancelled a todo you created {where}:\n{todo}",
		"dm.cancelled.many":  "@{actor} cancelled {count} todos you created {where}:\n{todo}",
		"dm.blocked":         "@{actor} marked a todo you created as blocked {where}:\n{todo}",
		"dm.blocked.many":    "@{actor} marked {count} todos you created as blocked {where}:\n{todo}",
		"dm.recurring":       "It is time for a recurring todo assigned to you {where}:\n{todo}",
		"dm.recurring.many":  "It is time for {count} recurring todos assigned to you {where}:\n{todo}",

		"thread.created":        "@{actor} added a todo from this thread:\n{todo}",
		"thread.created.many":   "@{actor} added {count} todos from this thread:\n{todo}",
		"thread.completed":      "@{actor} completed a todo from this thread:\n{todo}",
		"thread.completed.many": "@{actor} completed {count} todos from this thread:\n{todo}",
		"thread.cancelled":      "@{actor} cancelled a todo from this thread:\n{todo}",
		"thread.cancelled.many": "@{actor} cancelled {count} todos from this thread:\n{todo}",
		"thread.reopened":       "@{actor} reopened a todo from this thread:\n{todo}",
		"thread.reopened.many":  "@{actor} reopened {count} todos from this thread:\n{todo}",
		"thread.deleted":        "@{actor} deleted a todo from this thread:\n{todo}",
		"thread.deleted.many":   "@{actor} deleted {count} todos from this thread:\n{todo}",

		"blocked.reason": "_Blocked: {reason}_",
		"permalink":      "Permalink",

		"summary.header": "Daily summary. Your open todos:",

		"cmd.help": "Shared todo list of this channel.\n\n" +
			"* `/todo` or `/todo list`: open todos of this channel\n" +
			"* `/todo list all`: open and closed (done or cancelled) todos\n" +
			"* `/todo add [@user] <message>`: add a todo, optionally assigned to a member of the channel\n" +
			"* `/todo mine`: open todos assigned to you in all channels\n" +
			"* `/todo settings summary on|off`: daily summary of your assigned todos\n" +
			"* `/todo help`: this help\n\n" +
			"The list is also in the right-hand sidebar: use the Todos button in the channel header.",
		"cmd.list.header":      "Open todos of this channel:",
		"cmd.list.empty":       "This channel has no open todos.",
		"cmd.list.done":        "Closed:",
		"cmd.list.assignee":    "assigned to @{user}",
		"cmd.list.completed":   "completed by @{user}",
		"cmd.list.cancelled":   "cancelled by @{user}",
		"cmd.list.in_progress": "in progress",
		"cmd.list.blocked":     "blocked: {reason}",
		"cmd.add.usage":        "Write the todo after `/todo add`, for example: `/todo add @alice Prepare the release notes`.",
		"cmd.add.done":         "Todo added.",
		"cmd.add.unknown_user": "There is no user @{user}, so the todo was not added. To assign it, use an existing username; to start a todo with \"@\", write `\\@` instead.",
		"list.more":            "…and {count} more.",
		"cmd.add.assigned":     "Todo added and assigned to @{user}.",
		"cmd.mine.header":      "Open todos assigned to you:",
		"cmd.mine.empty":       "You have no open todos assigned to you.",
		"cmd.settings.usage":   "Use `/todo settings summary on` or `/todo settings summary off`.",
		"cmd.settings.on":      "Daily summary is on: once a day you will get a list of your open todos.",
		"cmd.settings.off":     "Daily summary is off.",
		"cmd.unknown":          "Unknown command `{command}`.",
		"cmd.error":            "Could not do that: {error}",
		"cmd.internal":         "Something went wrong. Please ask your system administrator to check the server logs.",
	},
	"ru": {
		"where.channel": "в канале [~{channel}]({link})",
		"where.dm":      "в личной переписке",
		"where.gm":      "в групповой переписке",

		"dm.assigned":        "@{actor} назначил(а) вам задачу {where}:\n{todo}",
		"dm.assigned.many":   "@{actor} назначил(а) вам задачи ({count}) {where}:\n{todo}",
		"dm.unassigned":      "@{actor} снял(а) с вас задачу {where}:\n{todo}",
		"dm.unassigned.many": "@{actor} снял(а) с вас задачи ({count}) {where}:\n{todo}",
		"dm.completed":       "@{actor} выполнил(а) созданную вами задачу {where}:\n{todo}",
		"dm.completed.many":  "@{actor} выполнил(а) созданные вами задачи ({count}) {where}:\n{todo}",
		"dm.cancelled":       "@{actor} отменил(а) созданную вами задачу {where}:\n{todo}",
		"dm.cancelled.many":  "@{actor} отменил(а) созданные вами задачи ({count}) {where}:\n{todo}",
		"dm.blocked":         "@{actor} отметил(а) созданную вами задачу как заблокированную {where}:\n{todo}",
		"dm.blocked.many":    "@{actor} отметил(а) созданные вами задачи ({count}) как заблокированные {where}:\n{todo}",
		"dm.recurring":       "Пора выполнить повторяющуюся задачу, назначенную вам, {where}:\n{todo}",
		"dm.recurring.many":  "Пора выполнить повторяющиеся задачи ({count}), назначенные вам, {where}:\n{todo}",

		"thread.created":        "@{actor} добавил(а) задачу из этого обсуждения:\n{todo}",
		"thread.created.many":   "@{actor} добавил(а) задачи ({count}) из этого обсуждения:\n{todo}",
		"thread.completed":      "@{actor} выполнил(а) задачу из этого обсуждения:\n{todo}",
		"thread.completed.many": "@{actor} выполнил(а) задачи ({count}) из этого обсуждения:\n{todo}",
		"thread.cancelled":      "@{actor} отменил(а) задачу из этого обсуждения:\n{todo}",
		"thread.cancelled.many": "@{actor} отменил(а) задачи ({count}) из этого обсуждения:\n{todo}",
		"thread.reopened":       "@{actor} снова открыл(а) задачу из этого обсуждения:\n{todo}",
		"thread.reopened.many":  "@{actor} снова открыл(а) задачи ({count}) из этого обсуждения:\n{todo}",
		"thread.deleted":        "@{actor} удалил(а) задачу из этого обсуждения:\n{todo}",
		"thread.deleted.many":   "@{actor} удалил(а) задачи ({count}) из этого обсуждения:\n{todo}",

		"blocked.reason": "_Заблокировано: {reason}_",
		"permalink":      "Ссылка на сообщение",

		"summary.header": "Ежедневная сводка. Ваши открытые задачи:",

		"cmd.help": "Общий список задач этого канала.\n\n" +
			"* `/todo` или `/todo list`: открытые задачи канала\n" +
			"* `/todo list all`: открытые и закрытые (выполненные или отменённые) задачи\n" +
			"* `/todo add [@user] <текст>`: добавить задачу, при желании сразу назначив её участнику канала\n" +
			"* `/todo mine`: открытые задачи, назначенные вам, во всех каналах\n" +
			"* `/todo settings summary on|off`: ежедневная сводка назначенных вам задач\n" +
			"* `/todo help`: эта справка\n\n" +
			"Список также открывается в правой панели: кнопка «Задачи» в заголовке канала.",
		"cmd.list.header":      "Открытые задачи канала:",
		"cmd.list.empty":       "В этом канале нет открытых задач.",
		"cmd.list.done":        "Закрытые:",
		"cmd.list.assignee":    "исполнитель @{user}",
		"cmd.list.completed":   "выполнил(а) @{user}",
		"cmd.list.cancelled":   "отменил(а) @{user}",
		"cmd.list.in_progress": "в работе",
		"cmd.list.blocked":     "заблокировано: {reason}",
		"cmd.add.usage":        "Напишите задачу после `/todo add`, например: `/todo add @alice Подготовить описание релиза`.",
		"cmd.add.done":         "Задача добавлена.",
		"cmd.add.unknown_user": "Пользователя @{user} нет, поэтому задача не добавлена. Чтобы назначить задачу, укажите существующее имя пользователя; чтобы начать текст задачи с «@», напишите `\\@`.",
		"list.more":            "…и ещё {count}.",
		"cmd.add.assigned":     "Задача добавлена и назначена @{user}.",
		"cmd.mine.header":      "Открытые задачи, назначенные вам:",
		"cmd.mine.empty":       "У вас нет открытых назначенных задач.",
		"cmd.settings.usage":   "Используйте `/todo settings summary on` или `/todo settings summary off`.",
		"cmd.settings.on":      "Ежедневная сводка включена: раз в день вы будете получать список своих открытых задач.",
		"cmd.settings.off":     "Ежедневная сводка выключена.",
		"cmd.unknown":          "Неизвестная команда `{command}`.",
		"cmd.error":            "Не получилось: {error}",
		"cmd.internal":         "Что-то пошло не так. Попросите системного администратора посмотреть логи сервера.",
	},
}

// language maps a Mattermost locale to one of the supported languages.
func language(locale string) string {
	if strings.HasPrefix(strings.ToLower(locale), "ru") {
		return "ru"
	}
	return "en"
}

// tr returns the text for key in the locale's language, with {name} placeholders replaced
// by the following name/value argument pairs.
func tr(locale, key string, args ...string) string {
	text, ok := translations[language(locale)][key]
	if !ok {
		text, ok = translations["en"][key]
	}
	if !ok {
		return key
	}
	if len(args) == 0 {
		return text
	}
	pairs := make([]string, 0, len(args))
	for i := 0; i+1 < len(args); i += 2 {
		pairs = append(pairs, "{"+args[i]+"}", args[i+1])
	}
	return strings.NewReplacer(pairs...).Replace(text)
}
