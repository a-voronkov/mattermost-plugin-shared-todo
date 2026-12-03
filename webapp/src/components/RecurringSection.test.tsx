import React from 'react';
import {act, fireEvent, render, screen} from '@testing-library/react';

import {series} from '../../test/recurring';
import {ApiError} from '../client';
import {getTranslator} from '../i18n';
import type {RecurringState} from '../types';
import {RecurringSection} from './RecurringSection';

const state: RecurringState = {series: [series], loaded: true, loading: false, error: '', shown: true, highlightedId: '', highlightVersion: 0, can_write: true};
const props = {count: 1, state, canWrite: true, siteURL: '', locale: 'en', users: {}, t: getTranslator('en'), onToggle: jest.fn(), onRetry: jest.fn(), onEdit: jest.fn(), onRun: jest.fn().mockResolvedValue(undefined), onPause: jest.fn().mockResolvedValue(undefined), onResume: jest.fn().mockResolvedValue(undefined), onDelete: jest.fn().mockResolvedValue(undefined)};

describe('RecurringSection', () => {
    beforeEach(() => jest.clearAllMocks());
    it('shows the count, opens on demand and hides the empty reader toggle', () => {
        const {rerender} = render(<RecurringSection {...props} state={undefined} count={3}/>);
        fireEvent.click(screen.getByRole('button', {name: 'Show recurring (3)'}));
        expect(props.onToggle).toHaveBeenCalledWith(true);
        expect(screen.queryByText(series.message)).toBeNull();
        rerender(<RecurringSection {...props} state={undefined} count={0} canWrite={false}/>);
        expect(screen.queryByRole('button')).toBeNull();
    });

    it('renders summary, next, paused and finished states with skip warnings', () => {
        render(<RecurringSection {...props} state={{...state, series: [
            {...series, message: 'First line\nSecond line', last_at: 1, last_skipped_at: 1, last_skip_reason: 'previous_active'},
            {...series, id: 'paused', message: 'Paused series', paused: true},
            {...series, id: 'finished', message: 'Finished series', next_at: 0, next: []},
        ]}}/>);
        expect(screen.getByText('First line')).not.toBeNull();
        expect(screen.queryByText(/Second line/)).toBeNull();
        expect(screen.getByText(/Next:/)).not.toBeNull();
        expect(screen.getByText('Paused')).not.toBeNull();
        expect(screen.getByText('Finished')).not.toBeNull();
        expect(screen.getByText(/the previous one is still open/)).not.toBeNull();
    });

    it.each([
        ['too_many_todos', 'the channel has too many active todos'],
        ['channel_archived', 'the channel is archived'],
        ['error', 'the instance could not be created'],
    ])('explains the skip reason %s', (reason, text) => {
        render(<RecurringSection {...props} state={{...state, series: [{...series, last_at: 1, last_skipped_at: 1, last_skip_reason: reason}]}}/>);
        expect(screen.getByText(new RegExp(text))).not.toBeNull();
    });

    it('edits, runs, pauses and confirms deletion through the menu', async () => {
        render(<RecurringSection {...props}/>);
        const open = () => fireEvent.click(screen.getByRole('button', {name: 'Recurring todo actions'}));
        open();
        fireEvent.click(screen.getByRole('menuitem', {name: 'Edit'}));
        expect(props.onEdit).toHaveBeenCalledWith(series);
        open();
        fireEvent.click(screen.getByRole('menuitem', {name: 'Create now'}));
        await act(async () => { await Promise.resolve(); });
        expect(props.onRun).toHaveBeenCalledWith(series);
        open();
        fireEvent.click(screen.getByRole('menuitem', {name: 'Pause'}));
        await act(async () => { await Promise.resolve(); });
        expect(props.onPause).toHaveBeenCalledWith(series);
        open();
        fireEvent.click(screen.getByRole('menuitem', {name: 'Delete'}));
        expect(props.onDelete).not.toHaveBeenCalled();
        fireEvent.click(screen.getByRole('menuitem', {name: 'Yes, delete'}));
        await act(async () => { await Promise.resolve(); });
        expect(props.onDelete).toHaveBeenCalledWith(series);
    });

    it('offers resume for a paused series and respects delete and write permissions', async () => {
        const paused = {...series, paused: true, can_delete: false};
        const {rerender} = render(<RecurringSection {...props} state={{...state, series: [paused]}}/>);
        fireEvent.click(screen.getByRole('button', {name: 'Recurring todo actions'}));
        expect(screen.queryByRole('menuitem', {name: 'Delete'})).toBeNull();
        fireEvent.click(screen.getByRole('menuitem', {name: 'Resume'}));
        await act(async () => { await Promise.resolve(); });
        expect(props.onResume).toHaveBeenCalledWith(paused);
        rerender(<RecurringSection {...props} canWrite={false}/>);
        expect(screen.queryByRole('button', {name: 'Recurring todo actions'})).toBeNull();
    });

    it('clears a historical skip warning after a later successful occurrence', () => {
        render(<RecurringSection {...props} state={{...state, series: [{...series, last_at: 2, last_skipped_at: 1, last_skip_reason: 'previous_active'}]}}/>);
        expect(screen.queryByText(/Skipped/)).toBeNull();
    });

    it('refocuses an already highlighted series on another instance activation', () => {
        const shown = {...state, highlightedId: series.id, highlightVersion: 1};
        const {rerender} = render(<RecurringSection {...props} state={shown}/>);
        const article = screen.getByRole('article', {name: series.message});
        expect(document.activeElement).toBe(article);
        screen.getByRole('button', {name: 'Hide recurring'}).focus();
        rerender(<RecurringSection {...props} state={{...shown, highlightVersion: 2}}/>);
        expect(document.activeElement).toBe(article);
    });

    it('keeps keyboard focus within deletion confirmation and restores it on Escape', () => {
        render(<RecurringSection {...props}/>);
        const toggle = screen.getByRole('button', {name: 'Recurring todo actions'});
        fireEvent.keyDown(toggle, {key: 'ArrowDown'});
        const menu = screen.getByRole('menu');
        fireEvent.keyDown(menu, {key: 'End'});
        expect(document.activeElement).toBe(screen.getByRole('menuitem', {name: 'Delete'}));
        fireEvent.click(document.activeElement as HTMLElement);
        expect(document.activeElement).toBe(screen.getByRole('menuitem', {name: 'Cancel'}));
        fireEvent.keyDown(menu, {key: 'End'});
        expect(document.activeElement).toBe(screen.getByRole('menuitem', {name: 'Yes, delete'}));
        fireEvent.keyDown(document, {key: 'Escape'});
        expect(document.activeElement).toBe(toggle);
        expect(props.onDelete).not.toHaveBeenCalled();
    });

    it('shows previous_active without closing the section', async () => {
        render(<RecurringSection {...props} onRun={jest.fn().mockRejectedValue(new ApiError('Conflict', 409, 'previous_active'))}/>);
        fireEvent.click(screen.getByRole('button', {name: 'Recurring todo actions'}));
        fireEvent.click(screen.getByRole('menuitem', {name: 'Create now'}));
        await act(async () => { await Promise.resolve(); });
        expect(screen.getByRole('alert').textContent).toContain('The previous instance is still open.');
    });

    it('shows load failures with retry, closes menus on Escape/outside click and highlights a series', () => {
        const {container} = render(<RecurringSection {...props} state={{...state, error: 'Load failed', highlightedId: series.id}}/>);
        fireEvent.click(screen.getByRole('button', {name: 'Retry'}));
        expect(props.onRetry).toHaveBeenCalledTimes(1);
        expect(container.querySelector('.shared-todo-recurring-item--highlighted')).not.toBeNull();
        const toggle = screen.getByRole('button', {name: 'Recurring todo actions'});
        fireEvent.click(toggle);
        fireEvent.keyDown(document, {key: 'Escape'});
        expect(screen.queryByRole('menu')).toBeNull();
        fireEvent.click(toggle);
        fireEvent.mouseDown(document.body);
        expect(screen.queryByRole('menu')).toBeNull();
    });
});
