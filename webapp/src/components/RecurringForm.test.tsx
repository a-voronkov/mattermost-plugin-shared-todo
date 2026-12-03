import React from 'react';
import {act, fireEvent, render, screen} from '@testing-library/react';

import {schedule, series} from '../../test/recurring';
import {ApiClient, ApiError} from '../client';
import {getTranslator} from '../i18n';
import {RecurringForm} from './RecurringForm';

const t = getTranslator('en');
const props = {channelId: 'channel-1', siteURL: '', locale: 'en', users: {}, t, onSubmit: jest.fn().mockResolvedValue(undefined), onClose: jest.fn()};
const tick = async () => act(async () => { jest.advanceTimersByTime(400); await Promise.resolve(); });

describe('RecurringForm', () => {
    beforeEach(() => {
        jest.useFakeTimers();
        jest.clearAllMocks();
        jest.spyOn(ApiClient.prototype, 'previewSchedule').mockResolvedValue({schedule, summary: 'Preview from server', next: series.next, rrule: ''});
    });
    afterEach(() => { jest.useRealTimers(); jest.restoreAllMocks(); });

    it('debounces the server preview and uses the Mattermost manual timezone', async () => {
        render(<RecurringForm {...props} currentUser={{id: 'u', username: 'u', first_name: '', last_name: '', nickname: '', timezone: {useAutomaticTimezone: 'false', manualTimezone: 'Asia/Tokyo'}}}/>);
        expect((screen.getByLabelText('Time zone') as HTMLInputElement).value).toBe('Asia/Tokyo');
        expect(ApiClient.prototype.previewSchedule).not.toHaveBeenCalled();
        fireEvent.change(screen.getByLabelText('Repeat every'), {target: {value: '2'}});
        await tick();
        expect(ApiClient.prototype.previewSchedule).toHaveBeenCalledTimes(1);
        expect(ApiClient.prototype.previewSchedule).toHaveBeenCalledWith(expect.objectContaining({interval: 2, timezone: 'Asia/Tokyo'}));
        expect(screen.getByText('Preview from server')).not.toBeNull();
        expect(screen.getByText(new Date(series.next[0] ?? 0).toLocaleString('en'))).not.toBeNull();
    });

    it('renders weekly toggles and monthly date and nth weekday controls', async () => {
        render(<RecurringForm {...props} series={series}/>);
        fireEvent.change(screen.getByLabelText('Repeat unit'), {target: {value: 'weekly'}});
        const monday = screen.getByRole('button', {name: 'Mo'});
        const before = monday.getAttribute('aria-pressed');
        fireEvent.click(monday);
        expect(monday.getAttribute('aria-pressed')).not.toBe(before);
        fireEvent.change(screen.getByLabelText('Repeat unit'), {target: {value: 'monthly'}});
        expect(screen.getByRole('button', {name: 'Last day'})).not.toBeNull();
        fireEvent.click(screen.getByRole('button', {name: 'Last day'}));
        await tick();
        expect(ApiClient.prototype.previewSchedule).toHaveBeenLastCalledWith(expect.objectContaining({freq: 'monthly', month_days: expect.arrayContaining([-1])}));
        fireEvent.change(screen.getByLabelText('Monthly pattern'), {target: {value: 'weekday'}});
        fireEvent.change(screen.getByLabelText('Week of the month'), {target: {value: '-1'}});
        fireEvent.change(screen.getByLabelText('Weekday'), {target: {value: 'FR'}});
        await tick();
        expect(ApiClient.prototype.previewSchedule).toHaveBeenLastCalledWith(expect.objectContaining({month_nth: {ordinal: -1, weekday: 'FR'}, month_days: undefined}));
    });

    it('defaults weekly recurrence to today even after choosing a different start date', async () => {
        jest.setSystemTime(Date.UTC(2026, 11, 3, 12));
        render(<RecurringForm {...props} series={series}/>);
        fireEvent.change(screen.getByLabelText('Start date'), {target: {value: '2026-12-07'}});
        fireEvent.change(screen.getByLabelText('Repeat unit'), {target: {value: 'weekly'}});
        expect(screen.getByRole('button', {name: 'Th'}).getAttribute('aria-pressed')).toBe('true');
        expect(screen.getByRole('button', {name: 'Mo'}).getAttribute('aria-pressed')).toBe('false');
        await tick();
        expect(ApiClient.prototype.previewSchedule).toHaveBeenLastCalledWith(expect.objectContaining({freq: 'weekly', start: '2026-12-07', weekdays: ['TH']}));
    });

    it('adds and removes time chips and shows server validation errors', async () => {
        jest.mocked(ApiClient.prototype.previewSchedule).mockRejectedValue(new Error('times is required'));
        render(<RecurringForm {...props}/>);
        fireEvent.change(screen.getByLabelText('Time to add'), {target: {value: '13:30'}});
        fireEvent.click(screen.getByRole('button', {name: 'Add time'}));
        expect(screen.getByRole('button', {name: 'Remove time 13:30'})).not.toBeNull();
        fireEvent.click(screen.getByRole('button', {name: 'Remove time 09:00'}));
        fireEvent.click(screen.getByRole('button', {name: 'Remove time 13:30'}));
        await tick();
        expect(screen.getByRole('alert').textContent).toBe('times is required');
    });

    it('ignores a stale preview response after the schedule changes', async () => {
        let resolve!: (value: {schedule: typeof schedule; summary: string; next: number[]; rrule: string}) => void;
        jest.mocked(ApiClient.prototype.previewSchedule).mockImplementationOnce(() => new Promise((done) => { resolve = done; }));
        render(<RecurringForm {...props}/>);
        await tick();
        fireEvent.change(screen.getByLabelText('Repeat every'), {target: {value: '3'}});
        await tick();
        expect(screen.getByText('Preview from server')).not.toBeNull();
        await act(async () => { resolve({schedule, summary: 'Stale preview', next: [], rrule: ''}); await Promise.resolve(); });
        expect(screen.queryByText('Stale preview')).toBeNull();
        expect(screen.getByText('Preview from server')).not.toBeNull();
    });

    it('uses the automatic Mattermost timezone and falls back to the browser', () => {
        const {unmount} = render(<RecurringForm {...props} currentUser={{id: 'u', username: 'u', first_name: '', last_name: '', nickname: '', timezone: {useAutomaticTimezone: true, automaticTimezone: 'Europe/Moscow', manualTimezone: 'Asia/Tokyo'}}}/>);
        expect((screen.getByLabelText('Time zone') as HTMLInputElement).value).toBe('Europe/Moscow');
        unmount();
        render(<RecurringForm {...props}/>);
        expect((screen.getByLabelText('Time zone') as HTMLInputElement).value).toBe(Intl.DateTimeFormat().resolvedOptions().timeZone);
    });

    it('falls back to the browser when a profile timezone is unusable', () => {
        render(<RecurringForm {...props} currentUser={{id: 'u', username: 'u', first_name: '', last_name: '', nickname: '', timezone: {useAutomaticTimezone: false, manualTimezone: 'Mars/Base'}}}/>);
        expect((screen.getByLabelText('Time zone') as HTMLInputElement).value).toBe(Intl.DateTimeFormat().resolvedOptions().timeZone);
    });

    it('sends an edited schedule with the original revision and reports the series limit', async () => {
        const onSubmit = jest.fn().mockRejectedValue(new ApiError('Limit', 409, 'too_many_series'));
        render(<RecurringForm {...props} series={series} onSubmit={onSubmit}/>);
        fireEvent.change(screen.getByLabelText('Repeat every'), {target: {value: '2'}});
        fireEvent.click(screen.getByRole('button', {name: 'Save'}));
        await act(async () => { await Promise.resolve(); });
        expect(onSubmit).toHaveBeenCalledWith(expect.objectContaining({expected_revision: 3, schedule: {...schedule, interval: 2}}));
        expect(screen.getByRole('alert').textContent).toBe('This channel already has 100 recurring series.');
    });

    it('supports Enter to submit and Escape to close while guarding repeated submissions', async () => {
        const onSubmit = jest.fn(() => new Promise<void>(() => {}));
        const onClose = jest.fn();
        render(<RecurringForm {...props} onSubmit={onSubmit} onClose={onClose}/>);
        const message = screen.getByRole('textbox', {name: 'Todo'});
        fireEvent.change(message, {target: {value: 'Keyboard task'}});
        fireEvent.keyDown(message, {key: 'Enter'});
        fireEvent.keyDown(message, {key: 'Enter'});
        expect(onSubmit).toHaveBeenCalledTimes(1);
        fireEvent.keyDown(message, {key: 'Escape'});
        expect(onClose).toHaveBeenCalledTimes(1);
    });

    it('submits a create payload once while pending and does not close a replacement form', async () => {
        let resolve!: () => void;
        const onSubmit = jest.fn(() => new Promise<void>((done) => { resolve = done; }));
        const onClose = jest.fn();
        const {unmount} = render(<RecurringForm {...props} onSubmit={onSubmit} onClose={onClose}/>);
        fireEvent.change(screen.getByRole('textbox', {name: 'Todo'}), {target: {value: ' New task '}});
        fireEvent.click(screen.getByRole('button', {name: 'Add'}));
        fireEvent.click(screen.getByRole('button', {name: 'Add'}));
        expect(onSubmit).toHaveBeenCalledTimes(1);
        expect(onSubmit).toHaveBeenCalledWith(expect.objectContaining({message: 'New task', schedule: expect.objectContaining({freq: 'daily', times: ['09:00']})}));
        unmount();
        await act(async () => { resolve(); await Promise.resolve(); });
        expect(onClose).not.toHaveBeenCalled();
    });

    it('edits against the original revision and omits an unchanged schedule', async () => {
        const onSubmit = jest.fn().mockResolvedValue(undefined);
        const {rerender} = render(<RecurringForm {...props} series={series} onSubmit={onSubmit}/>);
        fireEvent.change(screen.getByRole('textbox', {name: 'Description'}), {target: {value: ''}});
        rerender(<RecurringForm {...props} series={{...series, revision: 4}} onSubmit={onSubmit}/>);
        fireEvent.click(screen.getByRole('button', {name: 'Save'}));
        await act(async () => { await Promise.resolve(); });
        expect(onSubmit).toHaveBeenCalledWith({description: '', expected_revision: 3});
    });

    it('sends only the changed fields, never an unchanged assignee who may have left', async () => {
        const onSubmit = jest.fn().mockResolvedValue(undefined);
        render(<RecurringForm {...props} series={{...series, assignee_id: 'gone', auto_complete: true}} onSubmit={onSubmit}/>);
        fireEvent.change(screen.getByRole('textbox', {name: 'Todo'}), {target: {value: 'Fixed typo'}});
        fireEvent.click(screen.getByRole('button', {name: 'Save'}));
        await act(async () => { await Promise.resolve(); });
        expect(onSubmit).toHaveBeenCalledWith({message: 'Fixed typo', expected_revision: 3});
    });

    it('closes an unchanged edit without a request', async () => {
        const onSubmit = jest.fn().mockResolvedValue(undefined);
        const onClose = jest.fn();
        render(<RecurringForm {...props} series={series} onSubmit={onSubmit} onClose={onClose}/>);
        fireEvent.click(screen.getByRole('button', {name: 'Save'}));
        await act(async () => { await Promise.resolve(); });
        expect(onSubmit).not.toHaveBeenCalled();
        expect(onClose).toHaveBeenCalledTimes(1);
    });

    it('adds a time on Enter instead of submitting the form without it', async () => {
        const onSubmit = jest.fn().mockResolvedValue(undefined);
        render(<RecurringForm {...props} onSubmit={onSubmit}/>);
        fireEvent.change(screen.getByRole('textbox', {name: 'Todo'}), {target: {value: 'Task'}});
        const input = screen.getByLabelText('Time to add');
        fireEvent.change(input, {target: {value: '13:30'}});
        fireEvent.keyDown(input, {key: 'Enter'});
        expect(screen.getByRole('button', {name: 'Remove time 13:30'})).not.toBeNull();
        expect(onSubmit).not.toHaveBeenCalled();
    });

    it('keeps the last valid interval while the field is cleared or not a whole number', async () => {
        render(<RecurringForm {...props}/>);
        const interval = screen.getByLabelText('Repeat every') as HTMLInputElement;
        fireEvent.change(interval, {target: {value: '3'}});
        fireEvent.change(interval, {target: {value: ''}});
        expect(interval.value).toBe('');
        fireEvent.change(interval, {target: {value: '1.5'}});
        await tick();
        expect(ApiClient.prototype.previewSchedule).toHaveBeenLastCalledWith(expect.objectContaining({interval: 3}));
        fireEvent.blur(interval);
        expect(interval.value).toBe('3');
    });

    it('omits a schedule when weekday toggles are reverted in a different order', async () => {
        const weekly: typeof series = {...series, schedule: {...schedule, freq: 'weekly', weekdays: ['MO', 'FR']}};
        const onSubmit = jest.fn().mockResolvedValue(undefined);
        render(<RecurringForm {...props} series={weekly} onSubmit={onSubmit}/>);
        const monday = screen.getByRole('button', {name: 'Mo'});
        fireEvent.click(monday);
        fireEvent.click(monday);
        fireEvent.change(screen.getByRole('textbox', {name: 'Description'}), {target: {value: 'Changed'}});
        fireEvent.click(screen.getByRole('button', {name: 'Save'}));
        await act(async () => { await Promise.resolve(); });
        expect(onSubmit).toHaveBeenCalledWith({description: 'Changed', expected_revision: 3});
    });

    it('omits a monthly schedule when date toggles are reverted in a different order', async () => {
        const monthly: typeof series = {...series, schedule: {...schedule, freq: 'monthly', month_days: [1, 15, -1]}};
        const onSubmit = jest.fn().mockResolvedValue(undefined);
        render(<RecurringForm {...props} series={monthly} onSubmit={onSubmit}/>);
        const first = screen.getByRole('button', {name: 'Day 1'});
        fireEvent.click(first);
        fireEvent.click(first);
        fireEvent.change(screen.getByRole('textbox', {name: 'Description'}), {target: {value: 'Changed'}});
        fireEvent.click(screen.getByRole('button', {name: 'Save'}));
        await act(async () => { await Promise.resolve(); });
        expect(onSubmit).toHaveBeenCalledWith({description: 'Changed', expected_revision: 3});
    });

    it('keeps a stale draft open with a localized revision conflict', async () => {
        const onSubmit = jest.fn().mockRejectedValue(new ApiError('Conflict', 409, 'revision_mismatch'));
        render(<RecurringForm {...props} series={series} onSubmit={onSubmit}/>);
        fireEvent.change(screen.getByRole('textbox', {name: 'Description'}), {target: {value: 'Changed'}});
        fireEvent.click(screen.getByRole('button', {name: 'Save'}));
        await act(async () => { await Promise.resolve(); });
        expect(screen.getByRole('alert').textContent).toContain('Close and reopen');
    });
});
