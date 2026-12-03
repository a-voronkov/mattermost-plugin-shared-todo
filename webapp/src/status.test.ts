import {isActive, isClosed, statuses} from './status';
import type {Todo, TodoStatus} from './types';

const todoWithStatus = (status: TodoStatus): Todo => ({
    id: 'todo-1',
    channel_id: 'channel-1',
    message: 'Test',
    creator_id: 'user-1',
    status,
    revision: 1,
    create_at: 1,
    update_at: 1,
    can_delete: false,
    subtask_count: 0,
    subtask_done_count: 0,
});

describe('todo statuses', () => {
    it('keeps statuses in display order', () => {
        expect(statuses).toEqual(['open', 'in_progress', 'blocked', 'done', 'cancelled']);
    });

    it.each(['open', 'in_progress', 'blocked'] as TodoStatus[])('treats %s as active', (status) => {
        expect(isActive(todoWithStatus(status))).toBe(true);
        expect(isClosed(todoWithStatus(status))).toBe(false);
    });

    it.each(['done', 'cancelled'] as TodoStatus[])('treats %s as closed', (status) => {
        expect(isActive(todoWithStatus(status))).toBe(false);
        expect(isClosed(todoWithStatus(status))).toBe(true);
    });
});
