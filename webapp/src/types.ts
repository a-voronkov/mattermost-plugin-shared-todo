import type React from 'react';

export type TodoStatus = 'open' | 'in_progress' | 'blocked' | 'done' | 'cancelled';
export type TodoViewStatus = 'active' | 'closed';
export const PAGE_SIZE = 20;
// MAX_PAGE_SIZE is the most one request may ask for (the server's MaxPageSize). A view's
// limit grows past it with "Show more"; the client then reads it in several pages.
export const MAX_PAGE_SIZE = 1000;

export interface Todo {
    id: string;
    channel_id: string;
    parent_id?: string;
    message: string;
    description?: string;
    post_id?: string;
    post_permalink?: string;
    reply_to_thread?: boolean;
    creator_id: string;
    created_via?: string;
    assignee_id?: string;
    status: TodoStatus;
    revision: number;
    updated_by?: string;
    blocked_reason?: string;
    result?: string;
    external_ref?: string;
    auto_complete?: boolean;
    auto_completed?: boolean;
    create_at: number;
    update_at: number;
    completed_at?: number;
    completed_by?: string;
    can_delete: boolean;
    subtask_count: number;
    subtask_done_count: number;
    comment_count?: number;
    parent_message?: string;
}

export interface AssignedTodo extends Todo {
    channel_display_name: string;
    channel_name: string;
    channel_type: 'O' | 'P' | 'D' | 'G';
    team_name: string;
    can_write: boolean;
}

export interface TodoListResponse {
    channel_id: string;
    revision: number;
    todos: Todo[];
    open_count: number;
    done_count: number;
    can_write: boolean;
    total: number;
}

export interface AssignedResponse {todos: AssignedTodo[]; total: number}

export interface Comment {
    id: string;
    todo_id: string;
    user_id: string;
    created_via?: string;
    message: string;
    create_at: number;
    can_delete: boolean;
}

export interface CommentListResponse {comments: Comment[]; total: number}

export interface UserProfile {
    id: string;
    username: string;
    first_name: string;
    last_name: string;
    nickname: string;
    locale?: string;
    is_bot?: boolean;
}

export type Member = UserProfile;

export interface Channel {
    id: string;
    display_name: string;
    name: string;
    type: string;
    team_id: string;
}

export interface Team {id: string; name: string}

export interface Post {id: string; message: string; channel_id: string}

export interface HostState {
    entities: {
        channels: {currentChannelId: string; channels: Record<string, Channel | undefined>};
        users: {currentUserId: string; profiles: Record<string, UserProfile | undefined>};
        teams: {currentTeamId: string; teams: Record<string, Team | undefined>};
        general: {config: {SiteURL?: string}};
        posts: {posts: Record<string, Post | undefined>};
    };
}

export interface TodoViewState {
    todos: Todo[];
    total: number;
    limit: number;
    loading: boolean;
    error: string;
    loaded: boolean;
}

export interface ChannelListState {
    channel_id: string;
    revision: number;
    open_count: number;
    done_count: number;
    can_write: boolean;
    active: TodoViewState;
    closed: TodoViewState;
}

export interface AssignedListState {
    todos: AssignedTodo[];
    total: number;
    limit: number;
    loading: boolean;
    error: string;
    loaded: boolean;
}

export type RhsTab = 'channel' | 'assigned' | 'completed';

export interface AddFormState {
    open: boolean;
    prefillMessage: string;
    post_id: string;
    parent_id: string;
}

export interface PluginState {
    schemaVersion: number;
    channels: Record<string, ChannelListState | undefined>;
    assigned: AssignedListState;
    rhsTab: RhsTab;
    addForm: AddFormState;
    users: Record<string, UserProfile | undefined>;
}

export type RootState = HostState & Record<string, unknown>;

export interface CreateTodoInput {
    message: string;
    description?: string;
    assignee_id?: string;
    parent_id?: string;
    post_id?: string;
    reply_to_thread?: boolean;
}

export interface UpdateTodoInput {
    message?: string;
    description?: string;
    auto_complete?: boolean;
    result?: string;
    expected_revision?: number;
}

export interface Registry {
    registerReducer: (reducer: unknown) => void;
    registerRightHandSidebarComponent: (component: React.ComponentType, title: string) => {showRHSPlugin: unknown; toggleRHSPlugin: unknown};
    registerChannelHeaderButtonAction?: (icon: React.ReactNode, action: () => void, title: string, tooltip: string) => void;
    registerAppBarComponent?: (iconURL: string, action: () => void, tooltip: string) => void;
    registerPostDropdownMenuAction?: (title: string, action: (postId: string) => void) => void;
    registerWebSocketEventHandler?: (event: string, handler: (event: {data?: Record<string, unknown>}) => void) => void;
    registerReconnectHandler?: (handler: () => void) => void;
}

export interface PluginStore {
    dispatch: (action: unknown) => unknown;
    getState: () => RootState;
}
