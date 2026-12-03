import type {AssignedResponse, PluginState, RhsTab, SeriesListResponse, Todo, TodoListResponse, TodoViewStatus, UserProfile} from './types';

export const CHANNEL_REQUESTED = 'shared-todo/channel-requested' as const;
export const CHANNEL_RECEIVED = 'shared-todo/channel-received' as const;
export const CHANNEL_FAILED = 'shared-todo/channel-failed' as const;
export const ASSIGNED_REQUESTED = 'shared-todo/assigned-requested' as const;
export const ASSIGNED_RECEIVED = 'shared-todo/assigned-received' as const;
export const ASSIGNED_FAILED = 'shared-todo/assigned-failed' as const;
export const TODO_UPSERTED = 'shared-todo/todo-upserted' as const;
export const TODO_DELETED = 'shared-todo/todo-deleted' as const;
export const SET_TAB = 'shared-todo/set-tab' as const;
export const OPEN_ADD_FORM = 'shared-todo/open-add-form' as const;
export const CLOSE_ADD_FORM = 'shared-todo/close-add-form' as const;
export const USERS_RECEIVED = 'shared-todo/users-received' as const;
export const DISMISS_ERROR = 'shared-todo/dismiss-error' as const;
export const RECURRING_REQUESTED = 'shared-todo/recurring-requested' as const;
export const RECURRING_RECEIVED = 'shared-todo/recurring-received' as const;
export const RECURRING_FAILED = 'shared-todo/recurring-failed' as const;
export const SHOW_RECURRING = 'shared-todo/show-recurring' as const;
export const OPEN_RECURRING_FORM = 'shared-todo/open-recurring-form' as const;
export const CLOSE_RECURRING_FORM = 'shared-todo/close-recurring-form' as const;

export const recurringRequested = (channelId: string) => ({type: RECURRING_REQUESTED, channelId});
export const recurringReceived = (response: SeriesListResponse) => ({type: RECURRING_RECEIVED, response});
export const recurringFailed = (channelId: string, error: string) => ({type: RECURRING_FAILED, channelId, error});
export const showRecurring = (channelId: string, shown = true, highlightedId = '') => ({type: SHOW_RECURRING, channelId, shown, highlightedId});
export const openRecurringForm = (seriesId = '') => ({type: OPEN_RECURRING_FORM, seriesId});
export const closeRecurringForm = () => ({type: CLOSE_RECURRING_FORM});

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
    | ReturnType<typeof recurringRequested>
    | ReturnType<typeof recurringReceived>
    | ReturnType<typeof recurringFailed>
    | ReturnType<typeof showRecurring>
    | ReturnType<typeof openRecurringForm>
    | ReturnType<typeof closeRecurringForm>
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
