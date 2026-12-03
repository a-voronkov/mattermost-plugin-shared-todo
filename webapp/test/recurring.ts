import type {Schedule, Series} from '../src/types';

export const schedule: Schedule = {freq: 'daily', interval: 1, times: ['09:00'], timezone: 'UTC', start: '2026-12-03'};
export const series: Series = {
    id: 'series-1', channel_id: 'channel-1', message: 'Recurring task', description: 'Notes',
    schedule, creator_id: 'user-1', create_at: 1, update_at: 1, revision: 3,
    can_delete: true, rrule: 'RRULE:FREQ=DAILY', summary: 'Every day at 09:00 (UTC)',
    next: [Date.UTC(2026, 11, 4, 9)], next_at: Date.UTC(2026, 11, 4, 9),
};
