import {pluginId} from './manifest';
import type {AssignedResponse, CreateTodoInput, Todo, TodoListResponse, UpdateTodoInput, UserProfile} from './types';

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

function errorMessage(body: string, status: number): string {
    try {
        const parsed = JSON.parse(body) as {error?: string};
        return parsed.error || `Request failed (${status})`;
    } catch {
        return body || `Request failed (${status})`;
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
            throw new Error(errorMessage(body, response.status));
        }
        if (!body || response.status === 204) {
            return undefined as T;
        }
        return JSON.parse(body) as T;
    }

    getTodos(channelId: string, includeDone: boolean): Promise<TodoListResponse> {
        return this.request(`/channels/${encodeURIComponent(channelId)}/todos?include_done=${includeDone}`);
    }

    createTodo(channelId: string, input: CreateTodoInput): Promise<Todo> {
        return this.request(`/channels/${encodeURIComponent(channelId)}/todos`, {method: 'POST', body: JSON.stringify(input)});
    }

    editTodo(channelId: string, todoId: string, input: UpdateTodoInput): Promise<Todo> {
        return this.request(`/channels/${encodeURIComponent(channelId)}/todos/${encodeURIComponent(todoId)}`, {method: 'PATCH', body: JSON.stringify(input)});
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

    getMembers(channelId: string, term: string): Promise<UserProfile[]> {
        return this.request(`/channels/${encodeURIComponent(channelId)}/members?term=${encodeURIComponent(term)}`);
    }

    getAssigned(reminder: boolean): Promise<AssignedResponse> {
        const headers = reminder ? {'X-Timezone-Offset': String(new Date().getTimezoneOffset())} : undefined;
        return this.request(`/assigned?reminder=${reminder}`, {headers});
    }

    getUsersByIds(ids: string[]): Promise<UserProfile[]> {
        return this.request('/users/ids', {method: 'POST', body: JSON.stringify(ids)}, true);
    }
}
