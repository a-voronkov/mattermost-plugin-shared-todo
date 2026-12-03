import {initialState, reducer} from './reducer';
import {channelReceived, setShowCompleted, todoUpserted} from './actions';
import type {Todo, TodoListResponse} from './types';

const openTodo: Todo = {
    id: 'todo-1',
    channel_id: 'channel-1',
    message: 'Open item',
    creator_id: 'user-1',
    assignee_id: '',
    status: 'open',
    create_at: 100,
    update_at: 100,
    can_delete: true,
};

const response: TodoListResponse = {
    channel_id: 'channel-1',
    todos: [openTodo],
    open_count: 1,
    done_count: 0,
    can_write: true,
};

describe('reducer', () => {
    it('stores channel list responses by channel', () => {
        const state = reducer(initialState, channelReceived(response));
        expect(state.channels['channel-1']).toMatchObject({loaded: true, loading: false, open_count: 1});
        expect(state.channels['channel-1']?.todos).toEqual([openTodo]);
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

    it('persists the completed-items preference', () => {
        const setItem = jest.spyOn(Storage.prototype, 'setItem');
        const state = reducer(initialState, setShowCompleted(true));
        expect(state.showCompleted).toBe(true);
        expect(setItem).toHaveBeenCalledWith('shared-todo:show-completed', 'true');
    });
});
