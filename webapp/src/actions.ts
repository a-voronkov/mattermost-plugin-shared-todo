import type {AssignedResponse, PluginState, RhsTab, Todo, TodoListResponse, TodoViewStatus, UserProfile} from './types';

// Wire protocol v1 belongs to the paginated state schema. Old bundle closures can
// still dispatch after a live upgrade: never reuse their unversioned action names.
// Bump this namespace with future incompatible state/action payload changes.
export const CHANNEL_REQUESTED = 'shared-todo/v1/channel-requested' as const;
export const CHANNEL_RECEIVED = 'shared-todo/v1/channel-received' as const;
export const CHANNEL_FAILED = 'shared-todo/v1/channel-failed' as const;
export const ASSIGNED_REQUESTED = 'shared-todo/v1/assigned-requested' as const;
export const ASSIGNED_RECEIVED = 'shared-todo/v1/assigned-received' as const;
export const ASSIGNED_FAILED = 'shared-todo/v1/assigned-failed' as const;
export const TODO_UPSERTED = 'shared-todo/v1/todo-upserted' as const;
export const TODO_DELETED = 'shared-todo/v1/todo-deleted' as const;
export const SET_TAB = 'shared-todo/v1/set-tab' as const;
export const OPEN_ADD_FORM = 'shared-todo/v1/open-add-form' as const;
export const CLOSE_ADD_FORM = 'shared-todo/v1/close-add-form' as const;
export const USERS_RECEIVED = 'shared-todo/v1/users-received' as const;
export const DISMISS_ERROR = 'shared-todo/v1/dismiss-error' as const;

export const channelRequested = (channelId: string, status: TodoViewStatus, limit: number) => ({type: CHANNEL_REQUESTED, channelId, status, limit});
export const channelReceived = (status: TodoViewStatus, limit: number, response: TodoListResponse) => ({type: CHANNEL_RECEIVED, status, limit, response});
export const channelFailed = (channelId: string, status: TodoViewStatus, error: string) => ({type: CHANNEL_FAILED, channelId, status, error});
export const assignedRequested = (limit: number) => ({type: ASSIGNED_REQUESTED, limit});
export const assignedReceived = (limit: number, response: AssignedResponse) => ({type: ASSIGNED_RECEIVED, limit, response});
export const assignedFailed = (error: string) => ({type: ASSIGNED_FAILED, error});
// created marks a todo that is new: one not in a loaded page may then be added to it. Any other
// todo the pages do not hold is left to the refresh that follows, which knows where it goes.
export const todoUpserted = (todo: Todo, created = false) => ({type: TODO_UPSERTED, todo, created});
export const todoDeleted = (channelId: string, todoId: string) => ({type: TODO_DELETED, channelId, todoId});
export const setTab = (tab: RhsTab) => ({type: SET_TAB, tab});
export const openAddForm = (prefillMessage = '', postId = '', parentId = '') => ({type: OPEN_ADD_FORM, prefillMessage, postId, parentId});
export const closeAddForm = () => ({type: CLOSE_ADD_FORM});
export const usersReceived = (users: UserProfile[]) => ({type: USERS_RECEIVED, users});
export const dismissError = (target: 'assigned' | string, status: TodoViewStatus = 'active') => ({type: DISMISS_ERROR, target, status});

export type PluginAction =
    | ReturnType<typeof channelRequested>
    | ReturnType<typeof channelReceived>
    | ReturnType<typeof channelFailed>
    | ReturnType<typeof assignedRequested>
    | ReturnType<typeof assignedReceived>
    | ReturnType<typeof assignedFailed>
    | ReturnType<typeof todoUpserted>
    | ReturnType<typeof todoDeleted>
    | ReturnType<typeof setTab>
    | ReturnType<typeof openAddForm>
    | ReturnType<typeof closeAddForm>
    | ReturnType<typeof usersReceived>
    | ReturnType<typeof dismissError>;

export type PluginDispatch = (action: PluginAction) => void;
export type GetPluginState = () => PluginState;
