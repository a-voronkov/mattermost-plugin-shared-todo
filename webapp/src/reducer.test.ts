import {initialState, reducer} from './reducer';
import {channelReceived, openAddForm, setShowCompleted, todoUpserted} from './actions';
import type {AssignedTodo, Todo, TodoListResponse} from './types';

const openTodo: Todo = {
    id: 'todo-1',
    channel_id: 'channel-1',
    message: 'Open item',
    creator_id: 'user-1',
    assignee_id: '',
    status: 'open',
    revision: 1,
    create_at: 100,
    update_at: 100,
    can_delete: true,
    subtask_count: 0,
    subtask_done_count: 0,
};

const response: TodoListResponse = {
    channel_id: 'channel-1',
    revision: 1,
    todos: [openTodo],
    open_count: 1,
    done_count: 0,
    can_write: true,
};

describe('reducer', () => {
    it('stores channel list responses by channel', () => {
        const parent = {...openTodo, auto_complete: true, subtask_count: 2, subtask_done_count: 1};
        const withSubtasks = {...response, todos: [parent]};
        const state = reducer(initialState, channelReceived(withSubtasks));
        expect(state.channels['channel-1']).toMatchObject({loaded: true, loading: false, open_count: 1});
        expect(state.channels['channel-1']?.todos).toEqual([parent]);
    });

    it('moves a completed todo out of a list when completed items are hidden', () => {
        const loaded = reducer(initialState, channelReceived(response));
        const doneTodo = {...openTodo, status: 'done' as const, completed_at: 200, completed_by: 'user-2'};
        const state = reducer(loaded, todoUpserted(doneTodo, false));
        expect(state.channels['channel-1']?.todos).toEqual([]);
        expect(state.channels['channel-1']).toMatchObject({open_count: 0, done_count: 1});
    });

    it('keeps a completed todo when completed items are visible', () => {
        const loaded = reducer(initialState, channelReceived(response));
        const doneTodo = {...openTodo, status: 'done' as const, completed_at: 200, completed_by: 'user-2'};
        const state = reducer(loaded, todoUpserted(doneTodo, true));
        expect(state.channels['channel-1']?.todos[0]).toEqual(doneTodo);
    });

    it('keeps active statuses assigned and counts cancelled as closed', () => {
        const loaded = reducer(initialState, channelReceived(response));
        const assignedTodo: AssignedTodo = {
            ...openTodo,
            channel_display_name: 'Town Square',
            channel_name: 'town-square',
            channel_type: 'O',
            team_name: 'core',
            can_write: true,
        };
        const loadedWithAssigned = {...loaded, assigned: {...loaded.assigned, todos: [assignedTodo], loaded: true}};
        const blocked = {...openTodo, status: 'blocked' as const, revision: 2};
        const activeState = reducer(loadedWithAssigned, todoUpserted(blocked, false));
        expect(activeState.channels['channel-1']).toMatchObject({open_count: 1, done_count: 0});
        expect(activeState.channels['channel-1']?.todos).toEqual([blocked]);
        expect(activeState.assigned.todos[0]).toMatchObject({id: 'todo-1', status: 'blocked'});

        const cancelled = {...blocked, status: 'cancelled' as const, revision: 3};
        const closedState = reducer(activeState, todoUpserted(cancelled, false));
        expect(closedState.channels['channel-1']).toMatchObject({open_count: 0, done_count: 1});
        expect(closedState.channels['channel-1']?.todos).toEqual([]);
        expect(closedState.assigned.todos).toEqual([]);
    });

    it('keeps subtask and auto-completion fields when a todo is upserted', () => {
        const loaded = reducer(initialState, channelReceived(response));
        const updated = {
            ...openTodo,
            parent_id: 'parent-1',
            auto_complete: true,
            auto_completed: false,
            subtask_count: 3,
            subtask_done_count: 2,
        };
        const state = reducer(loaded, todoUpserted(updated, false));
        expect(state.channels['channel-1']?.todos[0]).toEqual(updated);
    });

    it('persists the completed-items preference', () => {
        const setItem = jest.spyOn(Storage.prototype, 'setItem');
        const state = reducer(initialState, setShowCompleted(true));
        expect(state.showCompleted).toBe(true);
        expect(setItem).toHaveBeenCalledWith('shared-todo:show-completed', 'true');
    });

    it('stores a preset parent when opening the add form', () => {
        const state = reducer(initialState, openAddForm('', '', 'parent-1'));
        expect(state.addForm).toEqual({open: true, prefillMessage: '', post_id: '', parent_id: 'parent-1'});
    });
});
