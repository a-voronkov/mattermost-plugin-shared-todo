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
    SET_SHOW_COMPLETED,
    SET_TAB,
    TODO_DELETED,
    TODO_UPSERTED,
    USERS_RECEIVED,
    type PluginAction,
} from './actions';
import {isActive, isClosed} from './status';
import type {ChannelListState, PluginState, Todo} from './types';

export const SHOW_COMPLETED_KEY = 'shared-todo:show-completed';

function storedShowCompleted(): boolean {
    try {
        return typeof localStorage !== 'undefined' && localStorage.getItem(SHOW_COMPLETED_KEY) === 'true';
    } catch {
        return false;
    }
}

export const initialState: PluginState = {
    channels: {},
    assigned: {todos: [], loading: false, error: '', loaded: false},
    rhsTab: 'channel',
    addForm: {open: false, prefillMessage: '', post_id: '', parent_id: ''},
    showCompleted: storedShowCompleted(),
    users: {},
};

const emptyChannel = (channelId: string): ChannelListState => ({
    channel_id: channelId,
    revision: 0,
    todos: [],
    open_count: 0,
    done_count: 0,
    can_write: false,
    loading: false,
    error: '',
    loaded: false,
});

function upsertTodo(list: ChannelListState, todo: Todo, includeDone: boolean): ChannelListState {
    const previous = list.todos.find((item) => item.id === todo.id);
    const openDelta = (isActive(todo) ? 1 : 0) - (previous && isActive(previous) ? 1 : 0);
    const doneDelta = (isClosed(todo) ? 1 : 0) - (previous && isClosed(previous) ? 1 : 0);
    const without = list.todos.filter((item) => item.id !== todo.id);
    const shouldKeep = isActive(todo) || includeDone;
    const todos = shouldKeep ? [todo, ...without] : without;
    return {
        ...list,
        todos,
        open_count: Math.max(0, list.open_count + openDelta),
        done_count: Math.max(0, list.done_count + doneDelta),
    };
}

export function reducer(state: PluginState = initialState, action: PluginAction): PluginState {
    switch (action.type) {
    case CHANNEL_REQUESTED: {
        const list = state.channels[action.channelId] ?? emptyChannel(action.channelId);
        return {...state, channels: {...state.channels, [action.channelId]: {...list, loading: true, error: ''}}};
    }
    case CHANNEL_RECEIVED:
        return {
            ...state,
            channels: {
                ...state.channels,
                [action.response.channel_id]: {...action.response, loading: false, error: '', loaded: true},
            },
        };
    case CHANNEL_FAILED: {
        const list = state.channels[action.channelId] ?? emptyChannel(action.channelId);
        return {...state, channels: {...state.channels, [action.channelId]: {...list, loading: false, error: action.error}}};
    }
    case ASSIGNED_REQUESTED:
        return {...state, assigned: {...state.assigned, loading: true, error: ''}};
    case ASSIGNED_RECEIVED:
        return {...state, assigned: {todos: action.response.todos, loading: false, error: '', loaded: true}};
    case ASSIGNED_FAILED:
        return {...state, assigned: {...state.assigned, loading: false, error: action.error}};
    case TODO_UPSERTED: {
        const list = state.channels[action.todo.channel_id];
        const channels = list ? {...state.channels, [action.todo.channel_id]: upsertTodo(list, action.todo, action.includeDone)} : state.channels;
        const assignedTodos = state.assigned.todos.map((todo) => todo.id === action.todo.id ? {...todo, ...action.todo} : todo)
            .filter(isActive);
        return {...state, channels, assigned: {...state.assigned, todos: assignedTodos}};
    }
    case TODO_DELETED: {
        const list = state.channels[action.channelId];
        if (!list) {
            return state;
        }
        const deleted = list.todos.find((todo) => todo.id === action.todoId);
        return {
            ...state,
            channels: {
                ...state.channels,
                [action.channelId]: {
                    ...list,
                    todos: list.todos.filter((todo) => todo.id !== action.todoId),
                    open_count: Math.max(0, list.open_count - (deleted && isActive(deleted) ? 1 : 0)),
                    done_count: Math.max(0, list.done_count - (deleted && isClosed(deleted) ? 1 : 0)),
                },
            },
            assigned: {...state.assigned, todos: state.assigned.todos.filter((todo) => todo.id !== action.todoId)},
        };
    }
    case SET_TAB:
        return {...state, rhsTab: action.tab};
    case SET_SHOW_COMPLETED:
        try {
            localStorage.setItem(SHOW_COMPLETED_KEY, String(action.show));
        } catch {
            // Storage may be disabled; the in-memory preference still works.
        }
        return {...state, showCompleted: action.show};
    case OPEN_ADD_FORM:
        return {...state, rhsTab: 'channel', addForm: {open: true, prefillMessage: action.prefillMessage, post_id: action.postId, parent_id: action.parentId}};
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
            return {...state, channels: {...state.channels, [action.target]: {...list, error: ''}}};
        }
    default:
        return state;
    }
}

export default reducer;
