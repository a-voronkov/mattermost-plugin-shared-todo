import {initialState, reducer} from './reducer';
import {assignedReceived, assignedRequested, channelReceived, channelRequested, openAddForm, todoDeleted, todoUpserted} from './actions';
import type {AssignedTodo, Todo, TodoListResponse} from './types';
import {closeRecurringForm, openRecurringForm, recurringFailed, recurringReceived, recurringRequested, showRecurring} from './actions';
import {series} from '../test/recurring';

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
    series_count: 1,
    can_write: true,
    total: 1,
};

describe('reducer', () => {
    it('tracks recurring requests, errors and visibility independently per channel', () => {
        let state = reducer(initialState, showRecurring('channel-1', true, series.id));
        state = reducer(state, recurringRequested('channel-1'));
        expect(state.recurring['channel-1']).toMatchObject({loading: true, shown: true, highlightedId: series.id});
        state = reducer(state, recurringReceived({channel_id: 'channel-1', series: [series], can_write: true}));
        state = reducer(state, recurringFailed('channel-2', 'No permission'));
        expect(state.recurring['channel-1']).toMatchObject({series: [series], loaded: true, loading: false, error: '', shown: true});
        expect(state.recurring['channel-2']).toMatchObject({loaded: false, error: 'No permission'});
        state = reducer(state, showRecurring('channel-1', false));
        expect(state.recurring['channel-1']?.shown).toBe(false);
        state = reducer(state, showRecurring('channel-1', true, series.id));
        const previousVersion = state.recurring['channel-1']?.highlightVersion;
        state = reducer(state, showRecurring('channel-1', true, series.id));
        expect(state.recurring['channel-1']?.highlightVersion).toBe((previousVersion ?? 0) + 1);
    });

    it('opens create/edit recurring forms and closes the other add form', () => {
        let state = reducer(initialState, openAddForm());
        state = reducer(state, openRecurringForm(series.id));
        expect(state.recurringForm).toEqual({open: true, seriesId: series.id});
        expect(state.addForm.open).toBe(false);
        expect(state.rhsTab).toBe('channel');
        state = reducer(state, closeRecurringForm());
        expect(state.recurringForm.open).toBe(false);
        state = reducer(state, openRecurringForm());
        state = reducer(state, openAddForm());
        expect(state.recurringForm.open).toBe(false);
    });

    it('keeps the newest series_count across independently loaded todo views', () => {
        const state = reducer(reducer(initialState, channelReceived('active', 20, {...response, revision: 5, series_count: 4})), channelReceived('closed', 20, {...response, revision: 4, series_count: 2}));
        expect(state.channels['channel-1']?.series_count).toBe(4);
    });
    it('stores channel list responses by channel', () => {
        const parent = {...openTodo, auto_complete: true, subtask_count: 2, subtask_done_count: 1};
        const withSubtasks = {...response, todos: [parent]};
        const state = reducer(initialState, channelReceived('active', 20, withSubtasks));
        expect(state.channels['channel-1']).toMatchObject({open_count: 1});
        expect(state.channels['channel-1']?.active).toMatchObject({loaded: true, loading: false});
        expect(state.channels['channel-1']?.active.todos).toEqual([parent]);
    });

    it('stores active and closed pages independently', () => {
        const doneTodo = {...openTodo, id: 'todo-2', status: 'done' as const};
        const activeLoaded = reducer(initialState, channelReceived('active', 20, response));
        const state = reducer(activeLoaded, channelReceived('closed', 20, {...response, todos: [doneTodo], total: 1, open_count: 1, done_count: 1}));

        expect(state.channels['channel-1']?.active.todos).toEqual([openTodo]);
        expect(state.channels['channel-1']?.closed.todos).toEqual([doneTodo]);
        expect(state.channels['channel-1']).toMatchObject({open_count: 1, done_count: 1});
    });

    it('raises a view limit when a larger page starts loading', () => {
        const loaded = reducer(initialState, channelReceived('active', 20, response));
        const channelState = reducer(loaded, channelRequested('channel-1', 'active', 40));
        const assignedState = reducer(channelState, assignedRequested(40));

        expect(assignedState.channels['channel-1']?.active).toMatchObject({limit: 40, loading: true});
        expect(assignedState.assigned).toMatchObject({limit: 40, loading: true});
    });

    it('moves an upserted todo between channel views', () => {
        const loaded = reducer(initialState, channelReceived('active', 20, response));
        const doneTodo = {...openTodo, status: 'done' as const, completed_at: 200, completed_by: 'user-2'};
        const state = reducer(loaded, todoUpserted(doneTodo));
        expect(state.channels['channel-1']?.active.todos).toEqual([]);
        expect(state.channels['channel-1']?.closed.todos).toEqual([doneTodo]);
        expect(state.channels['channel-1']).toMatchObject({open_count: 0, done_count: 1});
        expect(state.channels['channel-1']?.active.total).toBe(0);
        expect(state.channels['channel-1']?.closed.total).toBe(1);
    });

    it('adds a created todo, but leaves a paged-out one to the refresh', () => {
        const loaded = reducer(initialState, channelReceived('active', 20, response));
        const elsewhere = {...openTodo, id: 'todo-9', status: 'done' as const, revision: 4};
        const ignored = reducer(loaded, todoUpserted(elsewhere));
        expect(ignored.channels['channel-1']).toBe(loaded.channels['channel-1']);

        const created = {...openTodo, id: 'todo-10'};
        const state = reducer(loaded, todoUpserted(created, true));
        expect(state.channels['channel-1']?.active.todos.map((todo) => todo.id)).toEqual(['todo-10', 'todo-1']);
        expect(state.channels['channel-1']).toMatchObject({open_count: 2});
        expect(state.channels['channel-1']?.active.total).toBe(2);
    });

    it('keeps the channel counts of the newer answer when the views answer out of order', () => {
        const closedFirst = reducer(initialState, channelReceived('closed', 20, {...response, revision: 5, todos: [], open_count: 3, done_count: 7, total: 7}));
        const state = reducer(closedFirst, channelReceived('active', 20, {...response, revision: 4, open_count: 2, done_count: 6}));

        expect(state.channels['channel-1']).toMatchObject({revision: 5, open_count: 3, done_count: 7});
        expect(state.channels['channel-1']?.active).toMatchObject({loaded: true, total: 1});
    });

    it('does not count active descendants as additional page units', () => {
        const child = {...openTodo, id: 'child-1', parent_id: openTodo.id, message: 'Child'};
        const loaded = reducer(initialState, channelReceived('active', 20, {...response, todos: [openTodo, child], open_count: 2, total: 1}));
        const state = reducer(loaded, todoUpserted({...child, message: 'Updated child', revision: 2}));

        expect(state.channels['channel-1']?.active.total).toBe(1);
    });

    it('keeps active statuses assigned and counts cancelled as closed', () => {
        const loaded = reducer(initialState, channelReceived('active', 20, response));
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
        const activeState = reducer(loadedWithAssigned, todoUpserted(blocked));
        expect(activeState.channels['channel-1']).toMatchObject({open_count: 1, done_count: 0});
        expect(activeState.channels['channel-1']?.active.todos).toEqual([blocked]);
        expect(activeState.assigned.todos[0]).toMatchObject({id: 'todo-1', status: 'blocked'});

        const cancelled = {...blocked, status: 'cancelled' as const, revision: 3};
        const closedState = reducer(activeState, todoUpserted(cancelled));
        expect(closedState.channels['channel-1']).toMatchObject({open_count: 0, done_count: 1});
        expect(closedState.channels['channel-1']?.active.todos).toEqual([]);
        expect(closedState.channels['channel-1']?.closed.todos).toEqual([cancelled]);
        expect(closedState.assigned.todos).toEqual([]);
    });

    it('keeps subtask and auto-completion fields when a todo is upserted', () => {
        const loaded = reducer(initialState, channelReceived('active', 20, response));
        const updated = {
            ...openTodo,
            parent_id: 'parent-1',
            auto_complete: true,
            auto_completed: false,
            subtask_count: 3,
            subtask_done_count: 2,
        };
        const state = reducer(loaded, todoUpserted(updated));
        expect(state.channels['channel-1']?.active.todos[0]).toEqual(updated);
    });

    it('stores assigned totals and limits', () => {
        const state = reducer(initialState, assignedReceived(40, {todos: [], total: 23}));
        expect(state.assigned).toMatchObject({loaded: true, total: 23, limit: 40});
    });

    it('removes an assigned todo even when its channel view was never loaded', () => {
        const assignedTodo: AssignedTodo = {
            ...openTodo,
            channel_display_name: 'Elsewhere',
            channel_name: 'elsewhere',
            channel_type: 'O',
            team_name: 'core',
            can_write: true,
        };
        const loaded = reducer(initialState, assignedReceived(20, {todos: [assignedTodo], total: 1}));
        const state = reducer(loaded, todoDeleted(openTodo.channel_id, openTodo.id));

        expect(state.assigned.todos).toEqual([]);
        expect(state.assigned.total).toBe(0);
    });

    it('stores a preset parent when opening the add form', () => {
        const state = reducer(initialState, openAddForm('', '', 'parent-1'));
        expect(state.addForm).toEqual({open: true, prefillMessage: '', post_id: '', parent_id: 'parent-1'});
    });
});
