package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pkg/errors"
)

// Comments live apart from the channel's list, one KV record per todo: the list is read and
// written whole by every change, and comments would make it grow without bound. The list keeps
// only each todo's CommentCount, so that a list shows the counts without reading every record.
//
// Adding or deleting a comment does not change the todo's content: its Revision and UpdateAt
// stay, so an agent's expected_revision is not broken by somebody's comment. The channel list's
// revision does grow (CommentCount is stored in it), and the usual todos_changed event is sent.

const (
	commentKeyPrefix = "cmt_"

	// maxCommentRecordBytes bounds the stored comments of one todo, which every comment
	// request reads (and every change writes) whole. 500 comments of 4000 characters could
	// take several times more; past this size, as past MaxCommentsPerTodo, no comment is added.
	maxCommentRecordBytes = 2 << 20
)

// Comment is one comment of a todo.
type Comment struct {
	ID     string `json:"id"`
	TodoID string `json:"todo_id"`
	UserID string `json:"user_id"`
	// CreatedVia is the bot that wrote the comment for UserID; "" when the author wrote it.
	CreatedVia string `json:"created_via,omitempty"`
	Message    string `json:"message"`
	CreateAt   int64  `json:"create_at"`
}

// CommentView is a comment as returned to one user.
type CommentView struct {
	*Comment
	CanDelete bool `json:"can_delete"`
}

// CommentPage is a page of a todo's comments, newest first.
type CommentPage struct {
	Comments []*CommentView `json:"comments"`
	Total    int            `json:"total"`
}

// commentRecord is the stored comments of one todo, oldest first.
type commentRecord struct {
	ChannelID string     `json:"channel_id"`
	Comments  []*Comment `json:"comments"`
}

func commentKey(todoID string) string { return commentKeyPrefix + todoID }

// tooManyComments is the error of AppendComment for a todo at MaxCommentsPerTodo.
func tooManyComments() error {
	e := newAPIError(http.StatusConflict, "this todo has too many comments")
	e.Code = codeTooManyComments
	return e
}

func (s *Store) getComments(todoID string) (*commentRecord, []byte, error) {
	raw, appErr := s.api.KVGet(commentKey(todoID))
	if appErr != nil {
		return nil, nil, errors.Wrap(appErr, "failed to load todo comments")
	}
	record := &commentRecord{}
	if raw == nil {
		return record, nil, nil
	}
	if err := json.Unmarshal(raw, record); err != nil {
		return nil, nil, errors.Wrapf(err, "failed to decode the comments of todo %s", todoID)
	}
	return record, raw, nil
}

// GetComments returns the todo's comments, oldest first.
func (s *Store) GetComments(todoID string) ([]*Comment, error) {
	record, _, err := s.getComments(todoID)
	if err != nil {
		return nil, err
	}
	return record.Comments, nil
}

// CommentCount returns the number of the todo's comments.
func (s *Store) CommentCount(todoID string) (int, error) {
	comments, err := s.GetComments(todoID)
	return len(comments), err
}

// updateComments applies fn to the todo's comments and stores the result atomically, retrying
// on concurrent modification. An empty result deletes the record. fn returns errUnchanged to
// store nothing.
func (s *Store) updateComments(todoID, channelID string, fn func(*commentRecord) error) error {
	key := commentKey(todoID)
	for i := 0; i < storeRetries; i++ {
		contentionPause(i)
		record, raw, err := s.getComments(todoID)
		if err != nil {
			return err
		}
		record.ChannelID = channelID
		if err = fn(record); err != nil {
			if errors.Is(err, errUnchanged) {
				return nil
			}
			return err
		}
		var ok bool
		var appErr *model.AppError
		if len(record.Comments) == 0 {
			if raw == nil {
				return nil
			}
			ok, appErr = s.api.KVCompareAndDelete(key, raw)
		} else {
			updated, merr := json.Marshal(record)
			if merr != nil {
				return errors.Wrap(merr, "failed to encode todo comments")
			}
			if len(updated) > maxCommentRecordBytes && len(updated) > len(raw) {
				return tooManyComments()
			}
			ok, appErr = s.api.KVSetWithOptions(key, updated, model.PluginKVSetOptions{Atomic: true, OldValue: raw})
		}
		if appErr != nil {
			return errors.Wrap(appErr, "failed to save todo comments")
		}
		if ok {
			return nil
		}
	}
	return errStoreContention
}

// AppendComment adds the comment to its todo's comments.
func (s *Store) AppendComment(channelID string, c *Comment) error {
	return s.updateComments(c.TodoID, channelID, func(r *commentRecord) error {
		if len(r.Comments) >= MaxCommentsPerTodo {
			return tooManyComments()
		}
		r.Comments = append(r.Comments, c)
		return nil
	})
}

// RemoveComment deletes a comment if allow accepts it; it returns the removed comment, or nil
// when there is no such comment (then nothing is written).
func (s *Store) RemoveComment(todoID, channelID, commentID string, allow func(*Comment) error) (*Comment, error) {
	var removed *Comment
	err := s.updateComments(todoID, channelID, func(r *commentRecord) error {
		removed = nil
		for i, c := range r.Comments {
			if c.ID != commentID {
				continue
			}
			if err := allow(c); err != nil {
				return err
			}
			removed = c
			r.Comments = append(r.Comments[:i:i], r.Comments[i+1:]...)
			return nil
		}
		return errUnchanged
	})
	return removed, err
}

// DeleteComments removes all comments of the todo (it was deleted).
func (s *Store) DeleteComments(todoID string) error {
	if appErr := s.api.KVDelete(commentKey(todoID)); appErr != nil {
		return errors.Wrap(appErr, "failed to delete todo comments")
	}
	return nil
}

// --- service ---

// errTodoGone stops a count update for a todo that is not in the list (any more).
var errTodoGone = errors.New("todo gone")

// syncCommentCount stores the todo's current number of comments in the channel list, read
// inside the list update so that concurrent writers settle on the last count. It returns the
// list as stored (or as read, when the count was already right) and whether the count changed;
// errTodoGone, after removing the comments, when the todo is no longer in the list.
func (s *Service) syncCommentCount(channelID, todoID string) (*ChannelTodos, bool, error) {
	list, err := s.store.updateChannelBookkeeping(channelID, func(list *ChannelTodos) error {
		todo, _ := list.Find(todoID)
		if todo == nil {
			return errTodoGone
		}
		count, err := s.store.CommentCount(todoID)
		if err != nil {
			return err
		}
		if todo.CommentCount == count {
			return errUnchanged
		}
		todo.CommentCount = count
		return nil
	})
	switch {
	case errors.Is(err, errUnchanged):
		return list, false, nil
	case errors.Is(err, errTodoGone):
		// Deleted meanwhile: its comments go with it (the deletion may have run before this
		// comment was stored, so it could not remove it).
		s.dropComments(todoID)
		return nil, false, err
	case err != nil:
		return nil, false, err
	}
	return list, true, nil
}

// afterCommentChange brings the todo's count up to date after a comment was added or deleted,
// and tells the channel, even when the count came out the same (a comment deleted and another
// added meanwhile): open panels reload the comments. It never fails, since the comment change
// is stored: a count it could not update is repaired when the comments are next read. It
// returns errTodoGone when the todo was deleted meanwhile, and then the comments are gone.
func (s *Service) afterCommentChange(channelID, todoID string) error {
	list, _, err := s.syncCommentCount(channelID, todoID)
	if errors.Is(err, errTodoGone) {
		return err
	}
	if err != nil {
		s.api.LogWarn("Failed to update a comment count", "todo_id", todoID, "err", err.Error())
		if list, err = s.store.GetChannelTodos(channelID); err != nil {
			return nil
		}
		if todo, _ := list.Find(todoID); todo == nil {
			// Deleted meanwhile, and the count update could not see it: remove the comments
			// here, or nothing would (the todo's comments can no longer be read).
			s.dropComments(todoID)
			return errTodoGone
		}
	}
	s.publishCommentChange(channelID, list, todoID)
	return nil
}

// publishCommentChange tells the channel, and the assignee's "assigned to me", that the todo's
// comment count changed. The todo's revision did not.
func (s *Service) publishCommentChange(channelID string, list *ChannelTodos, todoID string) {
	todo, _ := list.Find(todoID)
	if todo == nil {
		return
	}
	revisions, _ := json.Marshal(map[string]int64{todo.ID: todo.Revision})
	s.api.PublishWebSocketEvent(WSEventTodosChanged, map[string]any{
		"channel_id":       channelID,
		"channel_revision": list.Rev,
		"actor_id":         "",
		"todo_ids":         todo.ID,
		"deleted_ids":      "",
		"revisions":        string(revisions),
	}, &model.WebsocketBroadcast{ChannelId: channelID})
	s.publishAssignedChanged(todo.AssigneeID)
}

func (s *Service) dropComments(todoID string) {
	if err := s.store.DeleteComments(todoID); err != nil {
		s.api.LogError("Failed to delete the comments of a deleted todo", "todo_id", todoID, "err", err.Error())
	}
}

// commentTodo returns the channel and the todo the comment request is about, checking the
// user may read (or, with write, change) the channel.
func (s *Service) commentTodo(userID, channelID, todoID string, write bool) (*model.Channel, *ChannelTodos, *Todo, error) {
	var channel *model.Channel
	var err error
	if write {
		channel, err = s.writableChannel(userID, channelID)
	} else {
		channel, err = s.readableChannel(userID, channelID)
	}
	if err != nil {
		return nil, nil, nil, err
	}
	if !model.IsValidId(todoID) {
		return nil, nil, nil, notFound("todo not found")
	}
	list, err := s.store.GetChannelTodos(channelID)
	if err != nil {
		return nil, nil, nil, err
	}
	todo, _ := list.Find(todoID)
	if todo == nil {
		return nil, nil, nil, notFound("todo not found")
	}
	return channel, list, todo, nil
}

// canDeleteComment reports whether the user may delete the comment: its author, the bot that
// wrote it for them, or a channel admin, if they may change the channel at all.
func (v *viewer) canDeleteComment(c *Comment) bool {
	return v.writer && (v.moderator || c.UserID == v.userID || (c.CreatedVia != "" && c.CreatedVia == v.userID))
}

// Comments returns a page of the todo's comments, newest first.
func (s *Service) Comments(userID, channelID, todoID string, p page) (*CommentPage, error) {
	channel, list, todo, err := s.commentTodo(userID, channelID, todoID, false)
	if err != nil {
		return nil, err
	}
	comments, err := s.store.GetComments(todoID)
	if err != nil {
		return nil, err
	}
	if len(comments) != todo.CommentCount {
		// A count update that failed after its comment was stored: repair it now, and tell
		// the channel if it changed. Readers repair too: the count is bookkeeping, not content.
		fresh, changed, serr := s.syncCommentCount(channelID, todoID)
		switch {
		case serr != nil && !errors.Is(serr, errTodoGone):
			s.api.LogWarn("Failed to repair a comment count", "todo_id", todoID, "err", serr.Error())
		case changed:
			s.publishCommentChange(channelID, fresh, todoID)
		}
		if serr == nil && fresh != nil {
			list = fresh
		}
	}
	v := s.newViewer(userID, channel, list)
	from, to := p.bounds(len(comments))
	out := &CommentPage{Comments: []*CommentView{}, Total: len(comments)}
	// Stored oldest first; the page counts from the newest.
	for i := len(comments) - 1 - from; i >= len(comments)-to; i-- {
		out.Comments = append(out.Comments, &CommentView{Comment: comments[i], CanDelete: v.canDeleteComment(comments[i])})
	}
	return out, nil
}

// AddCommentRequest is the input of Service.AddComment.
type AddCommentRequest struct {
	Message string `json:"message"`
	// AuthorID lets a bot write the comment for a member of the channel (see checkOnBehalf).
	AuthorID string `json:"author_id"`
}

// AddComment adds a comment to the todo.
func (s *Service) AddComment(userID, channelID, todoID string, req AddCommentRequest) (*CommentView, error) {
	message := strings.TrimSpace(req.Message)
	if message == "" {
		return nil, badRequest("message must not be empty")
	}
	if utf8.RuneCountInString(message) > MaxCommentLength {
		return nil, badRequest("message is too long")
	}
	channel, list, _, err := s.commentTodo(userID, channelID, todoID, true)
	if err != nil {
		return nil, err
	}
	comment := &Comment{ID: s.newID(), TodoID: todoID, UserID: userID, Message: message, CreateAt: s.now()}
	if req.AuthorID != "" && req.AuthorID != userID {
		if err = s.checkOnBehalf(userID, channel, req.AuthorID); err != nil {
			return nil, err
		}
		comment.UserID, comment.CreatedVia = req.AuthorID, userID
	}
	if err = s.store.AppendComment(channelID, comment); err != nil {
		return nil, err
	}
	// From here on the comment is stored: the answer is a success (an error would make a
	// client retry, and store it twice), unless the todo was deleted meanwhile and took the
	// comment with it.
	if errors.Is(s.afterCommentChange(channelID, todoID), errTodoGone) {
		return nil, notFound("todo not found")
	}
	v := s.newViewer(userID, channel, list)
	return &CommentView{Comment: comment, CanDelete: v.canDeleteComment(comment)}, nil
}

// DeleteComment deletes a comment of the todo: its author, the bot that wrote it for them, or
// a channel admin may.
func (s *Service) DeleteComment(userID, channelID, todoID, commentID string) error {
	channel, list, _, err := s.commentTodo(userID, channelID, todoID, true)
	if err != nil {
		return err
	}
	v := s.newViewer(userID, channel, list)
	removed, err := s.store.RemoveComment(todoID, channelID, commentID, func(c *Comment) error {
		if !v.canDeleteComment(c) {
			return forbidden("only the author of a comment or a channel admin can delete it")
		}
		return nil
	})
	if err != nil {
		return err
	}
	if removed == nil {
		return notFound("comment not found")
	}
	// The comment is gone; if its todo went too, so much the better.
	_ = s.afterCommentChange(channelID, todoID)
	return nil
}
