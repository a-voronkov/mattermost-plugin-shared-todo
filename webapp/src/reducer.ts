import {
    ASSIGNED_FAILED,
    ASSIGNED_RECEIVED,
    ASSIGNED_REQUESTED,
    CHANNEL_FAILED,
    CHANNEL_RECEIVED,
    CHANNEL_REQUESTED,
    CLOSE_ADD_FORM,
    DISMISS_ERROR,
    OPEN_ADD_FORM,
    SET_TAB,
    TODO_DELETED,
    TODO_UPSERTED,
    USERS_RECEIVED,
    RECURRING_REQUESTED,
    RECURRING_RECEIVED,
    RECURRING_FAILED,
    SHOW_RECURRING,
    OPEN_RECURRING_FORM,
    CLOSE_RECURRING_FORM,
    type PluginAction,
} from './actions';
import {isActive, isClosed} from './status';
import {PAGE_SIZE} from './types';
import type {ChannelListState, PluginState, RecurringState, Todo, TodoViewState} from './types';

export const initialState: PluginState = {
    // Bumped with the action namespace in actions.ts. 2: recurring series.
    schemaVersion: 2,
    channels: {},
    assigned: {todos: [], total: 0, limit: PAGE_SIZE, loading: false, error: '', loaded: false},
    rhsTab: 'channel',
    addForm: {open: false, prefillMessage: '', post_id: '', parent_id: ''},
    users: {},
    recurring: {},
    recurringForm: {open: false, seriesId: ''},
};

const emptyRecurring = (): RecurringState => ({series: [], loaded: false, loading: false, error: '', shown: false, highlightedId: '', highlightVersion: 0, can_write: false});

const emptyView = (): TodoViewState => ({
    todos: [],
    total: 0,
    limit: PAGE_SIZE,
    loading: false,
    error: '',
    loaded: false,
});

const emptyChannel = (channelId: string): ChannelListState => ({
    channel_id: channelId,
    revision: 0,
    open_count: 0,
    done_count: 0,
    series_count: 0,
    can_write: false,
    active: emptyView(),
    closed: emptyView(),
});

function updateView(view: TodoViewState, todo: Todo, keep: boolean, totalDelta: number): TodoViewState {
    const without = view.todos.filter((item) => item.id !== todo.id);
    const todos = keep ? [todo, ...without] : without;
    return {...view, todos, total: Math.max(0, view.total + totalDelta)};
}

function upsertTodo(list: ChannelListState, todo: Todo, created: boolean): ChannelListState {
    const previous = list.active.todos.find((item) => item.id === todo.id) ?? list.closed.todos.find((item) => item.id === todo.id);
    if (!previous && !created) {
        // Paged out: its old state, and so how the counts change, is unknown here.
        return list;
    }
    const hadActive = Boolean(previous && isActive(previous));
    const willBeActive = isActive(todo);
    const previousWasActiveRoot = Boolean(hadActive && (!previous?.parent_id || !list.active.todos.some((item) => item.id === previous?.parent_id)));
    const willBeActiveRoot = Boolean(willBeActive && (!todo.parent_id || !list.active.todos.some((item) => item.id === todo.parent_id && item.id !== todo.id)));
    const activeTotalDelta = (willBeActiveRoot ? 1 : 0) - (previousWasActiveRoot ? 1 : 0);
    const hadClosed = Boolean(previous && isClosed(previous));
    const willBeClosed = isClosed(todo);
    const closedTotalDelta = (willBeClosed ? 1 : 0) - (hadClosed ? 1 : 0);
    const openDelta = (isActive(todo) ? 1 : 0) - (previous && isActive(previous) ? 1 : 0);
    const doneDelta = (isClosed(todo) ? 1 : 0) - (previous && isClosed(previous) ? 1 : 0);
    return {
        ...list,
        active: updateView(list.active, todo, willBeActive, activeTotalDelta),
        closed: updateView(list.closed, todo, willBeClosed, closedTotalDelta),
        open_count: Math.max(0, list.open_count + openDelta),
        done_count: Math.max(0, list.done_count + doneDelta),
    };
}

export function reducer(state: PluginState = initialState, action: PluginAction): PluginState {
    // Mattermost retains this slice when a live plugin update replaces its reducer.
    // Old releases cached other shapes (flat channel lists; no series counts) and lack
    // slices added since (recurring). Invalidate only server-backed caches once, fill in
    // what an older schema did not have, and keep the source-linked add form and user
    // preferences.
    if (state.schemaVersion !== initialState.schemaVersion) {
        state = {
            ...initialState, ...state,
            schemaVersion: initialState.schemaVersion,
            channels: {}, assigned: initialState.assigned, recurring: {}, recurringForm: initialState.recurringForm,
        };
    }
    switch (action.type) {
    case RECURRING_REQUESTED:
    case RECURRING_FAILED:
    case SHOW_RECURRING: {
        const previous = state.recurring[action.channelId] ?? emptyRecurring();
        const changes = action.type === RECURRING_REQUESTED ? {loading: true, error: ''} :
            action.type === RECURRING_FAILED ? {loading: false, error: action.error} : {
                shown: action.shown, highlightedId: action.highlightedId,
                highlightVersion: previous.highlightVersion + (action.highlightedId ? 1 : 0),
            };
        return {...state, rhsTab: action.type === SHOW_RECURRING && action.shown ? 'channel' : state.rhsTab,
            recurring: {...state.recurring, [action.channelId]: {...previous, ...changes}}};
    }
    case RECURRING_RECEIVED: {
        const previous = state.recurring[action.response.channel_id] ?? emptyRecurring();
        return {...state, recurring: {...state.recurring, [action.response.channel_id]: {...previous, series: action.response.series, can_write: action.response.can_write, loaded: true, loading: false, error: ''}}};
    }
    case OPEN_RECURRING_FORM:
        return {...state, rhsTab: 'channel', addForm: {...state.addForm, open: false}, recurringForm: {open: true, seriesId: action.seriesId}};
    case CLOSE_RECURRING_FORM:
        return {...state, recurringForm: {open: false, seriesId: ''}};
    case CHANNEL_REQUESTED: {
        const list = state.channels[action.channelId] ?? emptyChannel(action.channelId);
        const view = list[action.status];
        return {...state, channels: {...state.channels, [action.channelId]: {...list, [action.status]: {...view, limit: action.limit, loading: true, error: ''}}}};
    }
    case CHANNEL_RECEIVED: {
        const list = state.channels[action.response.channel_id] ?? emptyChannel(action.response.channel_id);
        // The two views load separately: an answer older than the other view's keeps the
        // channel's counts that answer brought.
        const shared = action.response.revision >= list.revision ? {
            revision: action.response.revision,
            open_count: action.response.open_count,
            done_count: action.response.done_count,
            series_count: action.response.series_count ?? 0,
            can_write: action.response.can_write,
        } : {};
        return {
            ...state,
            channels: {
                ...state.channels,
                [action.response.channel_id]: {
                    ...list,
                    channel_id: action.response.channel_id,
                    ...shared,
                    [action.status]: {
                        todos: action.response.todos,
                        total: action.response.total,
                        limit: action.limit,
                        loading: false,
                        error: '',
                        loaded: true,
                    },
                },
            },
        };
    }
    case CHANNEL_FAILED: {
        const list = state.channels[action.channelId] ?? emptyChannel(action.channelId);
        return {...state, channels: {...state.channels, [action.channelId]: {...list, [action.status]: {...list[action.status], loading: false, error: action.error}}}};
    }
    case ASSIGNED_REQUESTED:
        return {...state, assigned: {...state.assigned, limit: action.limit, loading: true, error: ''}};
    case ASSIGNED_RECEIVED:
        return {...state, assigned: {todos: action.response.todos, total: action.response.total, limit: action.limit, loading: false, error: '', loaded: true}};
    case ASSIGNED_FAILED:
        return {...state, assigned: {...state.assigned, loading: false, error: action.error}};
    case TODO_UPSERTED: {
        const list = state.channels[action.todo.channel_id];
        const channels = list ? {...state.channels, [action.todo.channel_id]: upsertTodo(list, action.todo, action.created)} : state.channels;
        const hadAssigned = state.assigned.todos.some((todo) => todo.id === action.todo.id);
        const assignedTodos = state.assigned.todos.map((todo) => todo.id === action.todo.id ? {...todo, ...action.todo} : todo)
            .filter(isActive);
        const assignedTotal = hadAssigned && !isActive(action.todo) ? Math.max(0, state.assigned.total - 1) : state.assigned.total;
        return {...state, channels, assigned: {...state.assigned, todos: assignedTodos, total: assignedTotal}};
    }
    case TODO_DELETED: {
        const list = state.channels[action.channelId];
        const assignedDeleted = state.assigned.todos.some((todo) => todo.id === action.todoId);
        const assigned = {
            ...state.assigned,
            todos: state.assigned.todos.filter((todo) => todo.id !== action.todoId),
            total: Math.max(0, state.assigned.total - (assignedDeleted ? 1 : 0)),
        };
        if (!list) {
            return {...state, assigned};
        }
        const deleted = list.active.todos.find((todo) => todo.id === action.todoId) ?? list.closed.todos.find((todo) => todo.id === action.todoId);
        const deletedActiveRoot = Boolean(deleted && isActive(deleted) && (!deleted.parent_id || !list.active.todos.some((todo) => todo.id === deleted?.parent_id)));
        return {
            ...state,
            channels: {
                ...state.channels,
                [action.channelId]: {
                    ...list,
                    active: {
                        ...list.active,
                        todos: list.active.todos.filter((todo) => todo.id !== action.todoId),
                        total: Math.max(0, list.active.total - (deletedActiveRoot ? 1 : 0)),
                    },
                    closed: {
                        ...list.closed,
                        todos: list.closed.todos.filter((todo) => todo.id !== action.todoId),
                        total: Math.max(0, list.closed.total - (list.closed.todos.some((todo) => todo.id === action.todoId) ? 1 : 0)),
                    },
                    open_count: Math.max(0, list.open_count - (deleted && isActive(deleted) ? 1 : 0)),
                    done_count: Math.max(0, list.done_count - (deleted && isClosed(deleted) ? 1 : 0)),
                },
            },
            assigned,
        };
    }
    case SET_TAB:
        return {...state, rhsTab: action.tab};
    case OPEN_ADD_FORM:
        return {...state, rhsTab: 'channel', recurringForm: {open: false, seriesId: ''}, addForm: {open: true, prefillMessage: action.prefillMessage, post_id: action.postId, parent_id: action.parentId}};
    case CLOSE_ADD_FORM:
        return {...state, addForm: {open: false, prefillMessage: '', post_id: '', parent_id: ''}};
    case USERS_RECEIVED:
        return {...state, users: {...state.users, ...Object.fromEntries(action.users.map((user) => [user.id, user]))}};
    case DISMISS_ERROR:
        if (action.target === 'assigned') {
            return {...state, assigned: {...state.assigned, error: ''}};
        }
        {
            const list = state.channels[action.target];
            if (!list) {
                return state;
            }
            return {...state, channels: {...state.channels, [action.target]: {...list, [action.status]: {...list[action.status], error: ''}}}};
        }
    default:
        return state;
    }
}

export default reducer;
