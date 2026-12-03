package main

import (
	"bytes"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/mattermost/mattermost/server/public/model"
)

type wsEvent struct {
	Event     string
	Payload   map[string]any
	Broadcast *model.WebsocketBroadcast
}

// fakeAPI is an in-memory MattermostAPI for tests.
type fakeAPI struct {
	mu sync.Mutex

	kv       map[string][]byte
	expiry   map[string]int64 // key -> ExpireInSeconds of its last set
	channels map[string]*model.Channel
	members  map[string]map[string]bool // channel id -> user ids
	users    map[string]*model.User
	teams    map[string]*model.Team
	posts    map[string]*model.Post

	// permissions denied per "userID/channelID/permission" or "userID//permission"
	denied map[string]bool
	// granted extra permissions per "userID/channelID/permission" or "userID//permission"
	granted map[string]bool

	created   []*model.Post
	ephemeral []*model.Post
	events    []wsEvent

	// casFailures makes the next n KVCompareAndSet calls report a lost race.
	casFailures int
	// beforeCAS, if set, runs (once, then cleared) before a KVCompareAndSet, outside the lock:
	// a concurrent writer that slips in between a read and its compare-and-set.
	beforeCAS func(key string)
	// casErrorKey, if set, makes every KVCompareAndSet of that key fail with a store error.
	casErrorKey string

	siteURL       string
	locale        string
	hideFullNames bool
}

func newFakeAPI() *fakeAPI {
	return &fakeAPI{
		kv:       map[string][]byte{},
		expiry:   map[string]int64{},
		channels: map[string]*model.Channel{},
		members:  map[string]map[string]bool{},
		users:    map[string]*model.User{},
		teams:    map[string]*model.Team{},
		posts:    map[string]*model.Post{},
		denied:   map[string]bool{},
		granted:  map[string]bool{},
		siteURL:  "https://mm.example.com",
		locale:   "en",
	}
}

func notFoundErr(what string) *model.AppError {
	return model.NewAppError("fake", what+" not found", nil, "", http.StatusNotFound)
}

func (f *fakeAPI) addUser(username string) *model.User {
	u := &model.User{Id: model.NewId(), Username: username, Locale: "en"}
	f.users[u.Id] = u
	return u
}

func (f *fakeAPI) addTeam(name string) *model.Team {
	t := &model.Team{Id: model.NewId(), Name: name, DisplayName: name}
	f.teams[t.Id] = t
	return t
}

func (f *fakeAPI) addChannel(team *model.Team, typ model.ChannelType, name string, members ...*model.User) *model.Channel {
	ch := &model.Channel{Id: model.NewId(), Type: typ, Name: name, DisplayName: strings.ToUpper(name)}
	if team != nil {
		ch.TeamId = team.Id
	}
	if typ == model.ChannelTypeDirect && len(members) == 2 {
		ch.Name = model.GetDMNameFromIds(members[0].Id, members[1].Id)
	}
	f.channels[ch.Id] = ch
	f.members[ch.Id] = map[string]bool{}
	for _, m := range members {
		f.members[ch.Id][m.Id] = true
	}
	return ch
}

func (f *fakeAPI) addPost(channel *model.Channel, user *model.User, message string) *model.Post {
	p := &model.Post{Id: model.NewId(), ChannelId: channel.Id, UserId: user.Id, Message: message}
	f.posts[p.Id] = p
	return p
}

func (f *fakeAPI) eventsNamed(name string) []wsEvent {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []wsEvent
	for _, e := range f.events {
		if e.Event == name {
			out = append(out, e)
		}
	}
	return out
}

func (f *fakeAPI) dmsTo(userID string) []*model.Post {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []*model.Post
	for _, p := range f.created {
		if ch, ok := f.channels[p.ChannelId]; ok && ch.Type == model.ChannelTypeDirect && strings.Contains(ch.Name, userID) && p.RootId == "" {
			out = append(out, p)
		}
	}
	return out
}

// --- MattermostAPI ---

func (f *fakeAPI) KVGet(key string) ([]byte, *model.AppError) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.kv[key]
	if !ok {
		return nil, nil
	}
	return append([]byte(nil), v...), nil
}

func (f *fakeAPI) KVSet(key string, value []byte) *model.AppError {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.kv[key] = append([]byte(nil), value...)
	return nil
}

func (f *fakeAPI) KVCompareAndSet(key string, oldValue, newValue []byte) (bool, *model.AppError) {
	if hook := f.beforeCAS; hook != nil {
		f.beforeCAS = nil
		hook(key)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if key == f.casErrorKey {
		return false, model.NewAppError("fake", "the store is down", nil, "", http.StatusInternalServerError)
	}
	if f.casFailures > 0 {
		f.casFailures--
		return false, nil
	}
	cur, exists := f.kv[key]
	if oldValue == nil {
		if exists {
			return false, nil
		}
	} else if !exists || !bytes.Equal(cur, oldValue) {
		return false, nil
	}
	f.kv[key] = append([]byte(nil), newValue...)
	return true, nil
}

func (f *fakeAPI) KVCompareAndDelete(key string, oldValue []byte) (bool, *model.AppError) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cur, exists := f.kv[key]
	if !exists || !bytes.Equal(cur, oldValue) {
		return false, nil
	}
	delete(f.kv, key)
	delete(f.expiry, key)
	return true, nil
}

// KVSetWithOptions supports what the plugin uses: atomic or plain sets, with an optional
// expiry that is recorded (in seconds) but never enforced.
func (f *fakeAPI) KVSetWithOptions(key string, value []byte, options model.PluginKVSetOptions) (bool, *model.AppError) {
	if options.Atomic {
		ok, appErr := f.KVCompareAndSet(key, options.OldValue, value)
		if !ok || appErr != nil {
			return ok, appErr
		}
	} else if appErr := f.KVSet(key, value); appErr != nil {
		return false, appErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if options.ExpireInSeconds > 0 {
		f.expiry[key] = options.ExpireInSeconds
	} else {
		delete(f.expiry, key)
	}
	return true, nil
}

func (f *fakeAPI) KVDelete(key string) *model.AppError {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.kv, key)
	return nil
}

func (f *fakeAPI) GetChannel(channelID string) (*model.Channel, *model.AppError) {
	ch, ok := f.channels[channelID]
	if !ok {
		return nil, notFoundErr("channel")
	}
	return ch, nil
}

func (f *fakeAPI) GetChannelMember(channelID, userID string) (*model.ChannelMember, *model.AppError) {
	if !f.members[channelID][userID] {
		return nil, notFoundErr("member")
	}
	return &model.ChannelMember{ChannelId: channelID, UserId: userID}, nil
}

func (f *fakeAPI) GetDirectChannel(userID1, userID2 string) (*model.Channel, *model.AppError) {
	name := model.GetDMNameFromIds(userID1, userID2)
	for _, ch := range f.channels {
		if ch.Name == name {
			return ch, nil
		}
	}
	ch := &model.Channel{Id: model.NewId(), Type: model.ChannelTypeDirect, Name: name}
	f.channels[ch.Id] = ch
	f.members[ch.Id] = map[string]bool{userID1: true, userID2: true}
	return ch, nil
}

func (f *fakeAPI) GetTeam(teamID string) (*model.Team, *model.AppError) {
	t, ok := f.teams[teamID]
	if !ok {
		return nil, notFoundErr("team")
	}
	return t, nil
}

func permKey(userID, channelID string, p *model.Permission) string {
	return fmt.Sprintf("%s/%s/%s", userID, channelID, p.Id)
}

func (f *fakeAPI) HasPermissionTo(userID string, permission *model.Permission) bool {
	return f.granted[permKey(userID, "", permission)]
}

func (f *fakeAPI) HasPermissionToChannel(userID, channelID string, permission *model.Permission) bool {
	key := permKey(userID, channelID, permission)
	if f.denied[key] {
		return false
	}
	if f.granted[key] {
		return true
	}
	switch permission.Id {
	case model.PermissionReadChannel.Id, model.PermissionCreatePost.Id:
		return f.members[channelID][userID]
	}
	return false
}

func (f *fakeAPI) GetUser(userID string) (*model.User, *model.AppError) {
	u, ok := f.users[userID]
	if !ok {
		return nil, notFoundErr("user")
	}
	return u, nil
}

func (f *fakeAPI) GetUserByUsername(name string) (*model.User, *model.AppError) {
	for _, u := range f.users {
		if u.Username == name {
			return u, nil
		}
	}
	return nil, notFoundErr("user")
}

func (f *fakeAPI) GetUsersInChannel(channelID, _ string, _, perPage int) ([]*model.User, *model.AppError) {
	var out []*model.User
	for id := range f.members[channelID] {
		if u, ok := f.users[id]; ok {
			out = append(out, u)
		}
		if len(out) == perPage {
			break
		}
	}
	return out, nil
}

func (f *fakeAPI) SearchUsers(search *model.UserSearch) ([]*model.User, *model.AppError) {
	var out []*model.User
	for id := range f.members[search.InChannelId] {
		if u, ok := f.users[id]; ok && strings.HasPrefix(u.Username, search.Term) {
			out = append(out, u)
		}
	}
	return out, nil
}

func (f *fakeAPI) GetPost(postID string) (*model.Post, *model.AppError) {
	p, ok := f.posts[postID]
	if !ok {
		return nil, notFoundErr("post")
	}
	return p, nil
}

func (f *fakeAPI) CreatePost(post *model.Post) (*model.Post, *model.AppError) {
	f.mu.Lock()
	defer f.mu.Unlock()
	post.Id = model.NewId()
	f.created = append(f.created, post)
	return post, nil
}

func (f *fakeAPI) SendEphemeralPost(_ string, post *model.Post) *model.Post {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ephemeral = append(f.ephemeral, post)
	return post
}

func (f *fakeAPI) GetConfig() *model.Config {
	cfg := &model.Config{}
	cfg.SetDefaults()
	cfg.ServiceSettings.SiteURL = model.NewPointer(f.siteURL)
	cfg.LocalizationSettings.DefaultClientLocale = model.NewPointer(f.locale)
	cfg.PrivacySettings.ShowFullName = model.NewPointer(!f.hideFullNames)
	return cfg
}

func (f *fakeAPI) PublishWebSocketEvent(event string, payload map[string]any, broadcast *model.WebsocketBroadcast) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, wsEvent{Event: event, Payload: payload, Broadcast: broadcast})
}

func (f *fakeAPI) LogDebug(string, ...any) {}
func (f *fakeAPI) LogWarn(string, ...any)  {}
func (f *fakeAPI) LogError(string, ...any) {}
