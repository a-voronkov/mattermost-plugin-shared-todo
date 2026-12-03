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
    series_id?: string;
    occurrence_at?: number;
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
    series_count: number;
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
    timezone?: {useAutomaticTimezone?: boolean | string; automaticTimezone?: string; manualTimezone?: string};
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
    series_count: number;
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
    recurring: Record<string, RecurringState | undefined>;
    recurringForm: {open: boolean; seriesId: string};
}

export type Freq = 'daily' | 'weekly' | 'monthly';
export type Weekday = 'MO' | 'TU' | 'WE' | 'TH' | 'FR' | 'SA' | 'SU';
export interface Schedule {
    freq: Freq;
    interval: number;
    weekdays?: Weekday[];
    month_days?: number[];
    month_nth?: {ordinal: number; weekday: Weekday};
    times: string[];
    timezone: string;
    start: string;
    until?: string;
}
export interface Series {
    id: string;
    channel_id: string;
    message: string;
    description?: string;
    assignee_id?: string;
    auto_complete?: boolean;
    schedule: Schedule;
    paused?: boolean;
    creator_id: string;
    created_via?: string;
    create_at: number;
    update_at: number;
    revision: number;
    next_at?: number;
    last_at?: number;
    last_todo_id?: string;
    last_skipped_at?: number;
    last_skip_reason?: string;
    can_delete: boolean;
    rrule: string;
    summary: string;
    next: number[];
    active_instance_id?: string;
}
export interface SeriesInput {
    message: string;
    description?: string;
    assignee_id?: string;
    auto_complete?: boolean;
    schedule: Schedule;
}
export interface SchedulePreview {schedule: Schedule; rrule: string; summary: string; next: number[]}
export interface SeriesListResponse {channel_id: string; series: Series[]; can_write: boolean}
export interface RecurringState {
    series: Series[];
    loaded: boolean;
    loading: boolean;
    error: string;
    shown: boolean;
    highlightedId: string;
    highlightVersion: number;
    can_write: boolean;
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
