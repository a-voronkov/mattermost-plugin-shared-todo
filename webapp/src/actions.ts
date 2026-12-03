import type {AssignedResponse, PluginState, RhsTab, Todo, TodoListResponse, UserProfile} from './types';

export const CHANNEL_REQUESTED = 'shared-todo/channel-requested' as const;
export const CHANNEL_RECEIVED = 'shared-todo/channel-received' as const;
export const CHANNEL_FAILED = 'shared-todo/channel-failed' as const;
export const ASSIGNED_REQUESTED = 'shared-todo/assigned-requested' as const;
export const ASSIGNED_RECEIVED = 'shared-todo/assigned-received' as const;
export const ASSIGNED_FAILED = 'shared-todo/assigned-failed' as const;
export const TODO_UPSERTED = 'shared-todo/todo-upserted' as const;
export const TODO_DELETED = 'shared-todo/todo-deleted' as const;
export const SET_TAB = 'shared-todo/set-tab' as const;
export const SET_SHOW_COMPLETED = 'shared-todo/set-show-completed' as const;
export const OPEN_ADD_FORM = 'shared-todo/open-add-form' as const;
export const CLOSE_ADD_FORM = 'shared-todo/close-add-form' as const;
export const USERS_RECEIVED = 'shared-todo/users-received' as const;
export const DISMISS_ERROR = 'shared-todo/dismiss-error' as const;

export const channelRequested = (channelId: string) => ({type: CHANNEL_REQUESTED, channelId});
export const channelReceived = (response: TodoListResponse) => ({type: CHANNEL_RECEIVED, response});
export const channelFailed = (channelId: string, error: string) => ({type: CHANNEL_FAILED, channelId, error});
export const assignedRequested = () => ({type: ASSIGNED_REQUESTED});
export const assignedReceived = (response: AssignedResponse) => ({type: ASSIGNED_RECEIVED, response});
export const assignedFailed = (error: string) => ({type: ASSIGNED_FAILED, error});
export const todoUpserted = (todo: Todo, includeDone: boolean) => ({type: TODO_UPSERTED, todo, includeDone});
export const todoDeleted = (channelId: string, todoId: string) => ({type: TODO_DELETED, channelId, todoId});
export const setTab = (tab: RhsTab) => ({type: SET_TAB, tab});
export const setShowCompleted = (show: boolean) => ({type: SET_SHOW_COMPLETED, show});
export const openAddForm = (prefillMessage = '', postId = '', parentId = '') => ({type: OPEN_ADD_FORM, prefillMessage, postId, parentId});
export const closeAddForm = () => ({type: CLOSE_ADD_FORM});
export const usersReceived = (users: UserProfile[]) => ({type: USERS_RECEIVED, users});
export const dismissError = (target: 'assigned' | string) => ({type: DISMISS_ERROR, target});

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
    | ReturnType<typeof setShowCompleted>
    | ReturnType<typeof openAddForm>
    | ReturnType<typeof closeAddForm>
    | ReturnType<typeof usersReceived>
    | ReturnType<typeof dismissError>;

export type PluginDispatch = (action: PluginAction) => void;
export type GetPluginState = () => PluginState;
