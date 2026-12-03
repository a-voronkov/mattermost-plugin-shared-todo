import {pluginId} from './manifest';
import type {AssignedResponse, Comment, CommentListResponse, CreateTodoInput, Member, Todo, TodoListResponse, TodoStatus, TodoViewStatus, UpdateTodoInput, UserProfile} from './types';

function sitePath(siteURL: string): string {
    if (!siteURL) {
        return '';
    }
    try {
        const path = new URL(siteURL, window.location.origin).pathname;
        return path === '/' ? '' : path.replace(/\/$/, '');
    } catch {
        return siteURL.replace(/\/$/, '');
    }
}

function csrfToken(): string {
    const cookie = document.cookie.split('; ').find((part) => part.startsWith('MMCSRF='));
    return cookie ? decodeURIComponent(cookie.slice('MMCSRF='.length)) : '';
}

interface ErrorResponse {
    error?: string;
    code?: string;
    todo?: Todo;
}

export class ApiError extends Error {
    readonly status: number;
    readonly code?: string;
    readonly todo?: Todo;

    constructor(message: string, status: number, code?: string, todo?: Todo) {
        super(message);
        this.name = 'ApiError';
        this.status = status;
        this.code = code;
        this.todo = todo;
    }
}

function apiError(body: string, status: number): ApiError {
    try {
        const parsed = JSON.parse(body) as ErrorResponse;
        return new ApiError(parsed.error || `Request failed (${status})`, status, parsed.code, parsed.todo);
    } catch {
        return new ApiError(body || `Request failed (${status})`, status);
    }
}

export class ApiClient {
    private readonly baseURL: string;
    private readonly coreURL: string;

    constructor(siteURL: string) {
        const path = sitePath(siteURL);
        this.baseURL = `${path}/plugins/${pluginId}/api/v1`;
        this.coreURL = `${path}/api/v4`;
    }

    private async request<T>(path: string, options: RequestInit = {}, core = false): Promise<T> {
        const method = options.method ?? 'GET';
        const headers: Record<string, string> = {
            'X-Requested-With': 'XMLHttpRequest',
        };
        if (options.headers) {
            Object.assign(headers, options.headers as Record<string, string>);
        }
        if (method !== 'GET') {
            headers['X-CSRF-Token'] = csrfToken();
        }
        if (options.body) {
            headers['Content-Type'] = 'application/json';
        }
        const response = await fetch(`${core ? this.coreURL : this.baseURL}${path}`, {...options, method, headers});
        const body = await response.text();
        if (!response.ok) {
            throw apiError(body, response.status);
        }
        if (!body || response.status === 204) {
            return undefined as T;
        }
        return JSON.parse(body) as T;
    }

    getTodos(channelId: string, includeDone: boolean): Promise<TodoListResponse> {
        return this.request(`/channels/${encodeURIComponent(channelId)}/todos?include_done=${includeDone}`);
    }

    getTodoPage(channelId: string, status: TodoViewStatus, limit: number): Promise<TodoListResponse> {
        return this.request(`/channels/${encodeURIComponent(channelId)}/todos?status=${status}&limit=${limit}&offset=0`);
    }

    createTodo(channelId: string, input: CreateTodoInput): Promise<Todo> {
        return this.request(`/channels/${encodeURIComponent(channelId)}/todos`, {method: 'POST', body: JSON.stringify(input)});
    }

    editTodo(channelId: string, todoId: string, input: UpdateTodoInput): Promise<Todo> {
        return this.request(`/channels/${encodeURIComponent(channelId)}/todos/${encodeURIComponent(todoId)}`, {method: 'PATCH', body: JSON.stringify(input)});
    }

    setStatus(channelId: string, todoId: string, status: TodoStatus, blockedReason?: string, expectedRevision?: number): Promise<Todo> {
        return this.request(`/channels/${encodeURIComponent(channelId)}/todos/${encodeURIComponent(todoId)}/status`, {
            method: 'POST',
            body: JSON.stringify({status, blocked_reason: blockedReason, expected_revision: expectedRevision}),
        });
    }

    setParent(channelId: string, todoId: string, parentId: string): Promise<Todo> {
        return this.request(`/channels/${encodeURIComponent(channelId)}/todos/${encodeURIComponent(todoId)}/parent`, {method: 'POST', body: JSON.stringify({parent_id: parentId})});
    }

    assignTodo(channelId: string, todoId: string, assigneeId: string): Promise<Todo> {
        return this.request(`/channels/${encodeURIComponent(channelId)}/todos/${encodeURIComponent(todoId)}/assign`, {method: 'POST', body: JSON.stringify({assignee_id: assigneeId})});
    }

    completeTodo(channelId: string, todoId: string): Promise<Todo> {
        return this.request(`/channels/${encodeURIComponent(channelId)}/todos/${encodeURIComponent(todoId)}/complete`, {method: 'POST'});
    }

    reopenTodo(channelId: string, todoId: string): Promise<Todo> {
        return this.request(`/channels/${encodeURIComponent(channelId)}/todos/${encodeURIComponent(todoId)}/reopen`, {method: 'POST'});
    }

    deleteTodo(channelId: string, todoId: string): Promise<void> {
        return this.request(`/channels/${encodeURIComponent(channelId)}/todos/${encodeURIComponent(todoId)}`, {method: 'DELETE'});
    }

    getMembers(channelId: string, term: string): Promise<Member[]> {
        return this.request(`/channels/${encodeURIComponent(channelId)}/members?term=${encodeURIComponent(term)}`);
    }

    getAssigned(reminder: boolean, limit?: number): Promise<AssignedResponse> {
        const headers = reminder ? {'X-Timezone-Offset': String(new Date().getTimezoneOffset())} : undefined;
        const page = limit === undefined ? '' : `&limit=${limit}&offset=0`;
        return this.request(`/assigned?reminder=${reminder}${page}`, {headers});
    }

    getComments(channelId: string, todoId: string, limit: number): Promise<CommentListResponse> {
        return this.request(`/channels/${encodeURIComponent(channelId)}/todos/${encodeURIComponent(todoId)}/comments?limit=${limit}&offset=0`);
    }

    addComment(channelId: string, todoId: string, message: string): Promise<Comment> {
        return this.request(`/channels/${encodeURIComponent(channelId)}/todos/${encodeURIComponent(todoId)}/comments`, {method: 'POST', body: JSON.stringify({message})});
    }

    deleteComment(channelId: string, todoId: string, commentId: string): Promise<void> {
        return this.request(`/channels/${encodeURIComponent(channelId)}/todos/${encodeURIComponent(todoId)}/comments/${encodeURIComponent(commentId)}`, {method: 'DELETE'});
    }

    getUsersByIds(ids: string[]): Promise<UserProfile[]> {
        return this.request('/users/ids', {method: 'POST', body: JSON.stringify(ids)}, true);
    }
}
