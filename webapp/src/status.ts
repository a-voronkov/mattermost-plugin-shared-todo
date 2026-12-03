import type {Todo, TodoStatus} from './types';

export const statuses: readonly TodoStatus[] = ['open', 'in_progress', 'blocked', 'done', 'cancelled'];

export function isActive(todo: Pick<Todo, 'status'>): boolean {
    return todo.status === 'open' || todo.status === 'in_progress' || todo.status === 'blocked';
}

export function isClosed(todo: Pick<Todo, 'status'>): boolean {
    return todo.status === 'done' || todo.status === 'cancelled';
}
