import React from 'react';
import {fireEvent, render, screen, waitFor} from '@testing-library/react';

import {ApiError} from '../client';
import {getTranslator} from '../i18n';
import type {Todo, UserProfile} from '../types';
import {TodoItem} from './TodoItem';

const users: Record<string, UserProfile> = {
    creator: {id: 'creator', username: 'alex', first_name: 'Alex', last_name: '', nickname: ''},
    finisher: {id: 'finisher', username: 'maria', first_name: 'Maria', last_name: '', nickname: ''},
};

const openTodo: Todo = {
    id: 'todo-1',
    channel_id: 'channel-1',
    message: 'Ship the release',
    description: 'Check the notes',
    creator_id: 'creator',
    status: 'open',
    revision: 3,
    create_at: Date.UTC(2024, 0, 2),
    update_at: Date.UTC(2024, 0, 2),
    can_delete: false,
    subtask_count: 0,
    subtask_done_count: 0,
};

const handlers = {
    onSetStatus: jest.fn(),
    onEdit: jest.fn(),
    onAssign: jest.fn(),
    onDelete: jest.fn(),
    onAddSubtask: jest.fn(),
    onSetParent: jest.fn(),
    onError: jest.fn(),
};

describe('TodoItem', () => {
    beforeEach(() => {
        jest.clearAllMocks();
    });

    it('renders an open todo and hides delete without can_delete', () => {
        render(<TodoItem todo={openTodo} canWrite={true} siteURL='' locale='en' users={users} t={getTranslator('en')} {...handlers}/>);
        expect(screen.getByText('Ship the release')).not.toBeNull();
        expect(screen.getByText('Check the notes')).not.toBeNull();
        fireEvent.click(screen.getByRole('button', {name: 'Todo actions'}));
        expect(screen.queryByText('Delete')).toBeNull();
        expect(screen.getByRole('button', {name: 'Planned'})).not.toBeNull();
    });

    it('renders completion metadata and closed styling for a done todo', () => {
        const done = {...openTodo, status: 'done' as const, completed_at: Date.UTC(2024, 0, 3), completed_by: 'finisher'};
        const {container} = render(<TodoItem todo={done} canWrite={true} siteURL='' locale='en' users={users} t={getTranslator('en')} {...handlers}/>);
        expect(screen.getByText(/Completed by @maria/)).not.toBeNull();
        expect(screen.getByRole('button', {name: 'Done'})).not.toBeNull();
        expect(container.querySelector('.shared-todo-item--done')).not.toBeNull();
    });

    it('opens the status list and supports keyboard selection', () => {
        const onSetStatus = jest.fn();
        render(<TodoItem todo={openTodo} canWrite={true} siteURL='' locale='en' users={users} t={getTranslator('en')} {...handlers} onSetStatus={onSetStatus}/>);

        const statusButton = screen.getByRole('button', {name: 'Planned'});
        fireEvent.click(statusButton);
        let listbox = screen.getByRole('listbox', {name: 'Status'});
        expect(screen.getAllByRole('option')).toHaveLength(5);
        fireEvent.keyDown(listbox, {key: 'Escape'});
        expect(screen.queryByRole('listbox', {name: 'Status'})).toBeNull();

        fireEvent.click(statusButton);
        listbox = screen.getByRole('listbox', {name: 'Status'});
        fireEvent.keyDown(listbox, {key: 'ArrowDown'});
        fireEvent.keyDown(listbox, {key: 'Enter'});

        expect(onSetStatus).toHaveBeenCalledWith(openTodo, 'in_progress');
    });

    it('keeps status options out of the tab order while allowing mouse selection', () => {
        const onSetStatus = jest.fn();
        render(<TodoItem todo={openTodo} canWrite={true} siteURL='' locale='en' users={users} t={getTranslator('en')} {...handlers} onSetStatus={onSetStatus}/>);

        fireEvent.click(screen.getByRole('button', {name: 'Planned'}));
        const options = screen.getAllByRole('option');
        expect(options.every((option) => option.tabIndex === -1)).toBe(true);
        fireEvent.click(screen.getByRole('option', {name: 'In progress'}));

        expect(onSetStatus).toHaveBeenCalledWith(openTodo, 'in_progress');
    });

    it('closes the status list and blocked prompt when another todo receives a mouse down', () => {
        render(
            <div>
                <TodoItem todo={openTodo} canWrite={true} siteURL='' locale='en' users={users} t={getTranslator('en')} {...handlers}/>
                <TodoItem todo={{...openTodo, id: 'todo-2'}} canWrite={true} siteURL='' locale='en' users={users} t={getTranslator('en')} {...handlers}/>
            </div>,
        );

        const [first, second] = screen.getAllByRole('button', {name: 'Planned'}) as [HTMLElement, HTMLElement];
        fireEvent.click(first);
        fireEvent.mouseDown(second);
        expect(screen.queryByRole('listbox', {name: 'Status'})).toBeNull();

        fireEvent.click(first);
        fireEvent.click(screen.getByRole('option', {name: /Blocked/}));
        expect(screen.getByRole('dialog', {name: 'Blocked'})).not.toBeNull();
        fireEvent.mouseDown(second);
        expect(screen.queryByRole('dialog', {name: 'Blocked'})).toBeNull();
    });

    it('returns focus to the status button after a successful selection', async () => {
        render(<TodoItem todo={openTodo} canWrite={true} siteURL='' locale='en' users={users} t={getTranslator('en')} {...handlers}/>);

        const statusButton = screen.getByRole('button', {name: 'Planned'});
        fireEvent.click(statusButton);
        fireEvent.click(screen.getByRole('option', {name: 'In progress'}));

        await waitFor(() => expect(document.activeElement).toBe(statusButton));
    });

    it('requires a reason before setting blocked', () => {
        const onSetStatus = jest.fn();
        render(<TodoItem todo={openTodo} canWrite={true} siteURL='' locale='en' users={users} t={getTranslator('en')} {...handlers} onSetStatus={onSetStatus}/>);

        fireEvent.click(screen.getByRole('button', {name: 'Planned'}));
        fireEvent.click(screen.getByRole('option', {name: /Blocked/}));
        const confirm = screen.getByRole('button', {name: 'Confirm'});
        expect((confirm as HTMLButtonElement).disabled).toBe(true);
        fireEvent.change(screen.getByRole('textbox', {name: 'Reason'}), {target: {value: 'Waiting for review'}});
        expect((confirm as HTMLButtonElement).disabled).toBe(false);
        fireEvent.click(confirm);

        expect(onSetStatus).toHaveBeenCalledWith(openTodo, 'blocked', 'Waiting for review');
    });

    it('allows changing the reason of an already blocked todo', () => {
        const onSetStatus = jest.fn();
        const blocked = {...openTodo, status: 'blocked' as const, blocked_reason: 'Old reason'};
        render(<TodoItem todo={blocked} canWrite={true} siteURL='' locale='en' users={users} t={getTranslator('en')} {...handlers} onSetStatus={onSetStatus}/>);

        fireEvent.click(screen.getByRole('button', {name: 'Blocked'}));
        fireEvent.click(screen.getByRole('option', {name: /Blocked/}));
        const reason = screen.getByRole('textbox', {name: 'Reason'});
        expect((reason as HTMLInputElement).value).toBe('Old reason');
        fireEvent.change(reason, {target: {value: 'New reason'}});
        fireEvent.click(screen.getByRole('button', {name: 'Confirm'}));

        expect(onSetStatus).toHaveBeenCalledWith(blocked, 'blocked', 'New reason');
    });

    it('closes the blocked prompt without a request when its reason is unchanged', () => {
        const onSetStatus = jest.fn();
        const blocked = {...openTodo, status: 'blocked' as const, blocked_reason: 'Same reason'};
        render(<TodoItem todo={blocked} canWrite={true} siteURL='' locale='en' users={users} t={getTranslator('en')} {...handlers} onSetStatus={onSetStatus}/>);

        fireEvent.click(screen.getByRole('button', {name: 'Blocked'}));
        fireEvent.click(screen.getByRole('option', {name: /Blocked/}));
        fireEvent.click(screen.getByRole('button', {name: 'Confirm'}));

        expect(onSetStatus).not.toHaveBeenCalled();
        expect(screen.queryByRole('dialog', {name: 'Blocked'})).toBeNull();
    });

    it('does not open the status menu for read-only users', () => {
        render(<TodoItem todo={openTodo} canWrite={false} siteURL='' locale='en' users={users} t={getTranslator('en')} {...handlers}/>);
        expect(screen.queryByRole('button', {name: 'Planned'})).toBeNull();
        expect(screen.getByText('Planned')).not.toBeNull();
        expect(screen.queryByRole('listbox', {name: 'Status'})).toBeNull();
    });

    it('does not allow status changes while editing', () => {
        render(<TodoItem todo={openTodo} canWrite={true} siteURL='' locale='en' users={users} t={getTranslator('en')} {...handlers}/>);
        fireEvent.click(screen.getByRole('button', {name: 'Todo actions'}));
        fireEvent.click(screen.getByRole('menuitem', {name: 'Edit'}));

        expect(screen.queryByRole('button', {name: 'Planned'})).toBeNull();
        expect(screen.getByText('Planned')).not.toBeNull();
        expect(screen.queryByRole('listbox', {name: 'Status'})).toBeNull();
    });

    it('shows auto-complete in edit mode only for todos with subtasks', () => {
        const parent = {...openTodo, subtask_count: 1, subtask_done_count: 0, auto_complete: true};
        const {rerender} = render(<TodoItem todo={parent} canWrite={true} siteURL='' locale='en' users={users} t={getTranslator('en')} {...handlers}/>);
        fireEvent.click(screen.getByRole('button', {name: 'Todo actions'}));
        fireEvent.click(screen.getByRole('menuitem', {name: 'Edit'}));
        expect((screen.getByRole('checkbox', {name: 'Close when all subtasks are done'}) as HTMLInputElement).checked).toBe(true);

        rerender(<TodoItem todo={{...openTodo, subtask_count: 0}} canWrite={true} siteURL='' locale='en' users={users} t={getTranslator('en')} {...handlers}/>);
        expect(screen.queryByRole('checkbox', {name: 'Close when all subtasks are done'})).toBeNull();
    });

    it('labels automatically completed todos and assigned subtasks', () => {
        const done = {...openTodo, parent_id: 'parent-1', status: 'done' as const, auto_completed: true, completed_at: Date.UTC(2024, 0, 3), completed_by: 'finisher'};
        render(<TodoItem todo={done} assignedView={true} parentMessage='Prepare launch' canWrite={true} siteURL='' locale='en' users={users} t={getTranslator('en')} {...handlers}/>);
        expect(screen.getByText(/Closed automatically/)).not.toBeNull();
        expect(screen.getByText(/Prepare launch/)).not.toBeNull();
    });

    it('saves only the fields that changed', () => {
        const onEdit = jest.fn();
        render(<TodoItem todo={openTodo} canWrite={true} siteURL='' locale='en' users={users} t={getTranslator('en')} {...handlers} onEdit={onEdit}/>);
        fireEvent.click(screen.getByRole('button', {name: 'Todo actions'}));
        fireEvent.click(screen.getByRole('menuitem', {name: 'Edit'}));
        fireEvent.change(screen.getByRole('textbox', {name: 'Description'}), {target: {value: 'New notes'}});
        fireEvent.click(screen.getByRole('button', {name: 'Save'}));
        expect(onEdit).toHaveBeenCalledWith(openTodo, {description: 'New notes', expected_revision: 3});
    });

    it('sends auto_complete only for a todo with subtasks', () => {
        const onEdit = jest.fn();
        const parent = {...openTodo, subtask_count: 2, subtask_done_count: 1};
        render(<TodoItem todo={parent} canWrite={true} siteURL='' locale='en' users={users} t={getTranslator('en')} {...handlers} onEdit={onEdit}/>);
        fireEvent.click(screen.getByRole('button', {name: 'Todo actions'}));
        fireEvent.click(screen.getByRole('menuitem', {name: 'Edit'}));
        fireEvent.click(screen.getByRole('checkbox', {name: 'Close when all subtasks are done'}));
        fireEvent.click(screen.getByRole('button', {name: 'Save'}));
        expect(onEdit).toHaveBeenCalledWith(parent, {auto_complete: true, expected_revision: 3});
    });

    it('keeps the edit-start revision when the todo changes while editing', () => {
        const onEdit = jest.fn();
        const {rerender} = render(<TodoItem todo={openTodo} canWrite={true} siteURL='' locale='en' users={users} t={getTranslator('en')} {...handlers} onEdit={onEdit}/>);
        fireEvent.click(screen.getByRole('button', {name: 'Todo actions'}));
        fireEvent.click(screen.getByRole('menuitem', {name: 'Edit'}));
        fireEvent.change(screen.getByRole('textbox', {name: 'Description'}), {target: {value: 'My edit'}});

        const changedMeanwhile = {...openTodo, description: 'Server edit', revision: 4};
        rerender(<TodoItem todo={changedMeanwhile} canWrite={true} siteURL='' locale='en' users={users} t={getTranslator('en')} {...handlers} onEdit={onEdit}/>);
        fireEvent.click(screen.getByRole('button', {name: 'Save'}));

        expect(onEdit).toHaveBeenCalledWith(changedMeanwhile, {description: 'My edit', expected_revision: 3});
    });

    it('edits and renders a result', () => {
        const onEdit = jest.fn();
        const withResult = {...openTodo, result: '[Release](https://example.test/release)'};
        render(<TodoItem todo={withResult} canWrite={true} siteURL='' locale='en' users={users} t={getTranslator('en')} {...handlers} onEdit={onEdit}/>);
        expect(screen.getByText(/Release/)).not.toBeNull();

        fireEvent.click(screen.getByRole('button', {name: 'Todo actions'}));
        fireEvent.click(screen.getByRole('menuitem', {name: 'Edit'}));
        fireEvent.change(screen.getByRole('textbox', {name: 'Result'}), {target: {value: 'Published'}});
        fireEvent.click(screen.getByRole('button', {name: 'Save'}));

        expect(onEdit).toHaveBeenCalledWith(withResult, {result: 'Published', expected_revision: 3});
    });

    it('renders the reason for a blocked todo', () => {
        const blocked = {...openTodo, status: 'blocked' as const, blocked_reason: 'Waiting for approval'};
        render(<TodoItem todo={blocked} canWrite={true} siteURL='' locale='en' users={users} t={getTranslator('en')} {...handlers}/>);
        expect(screen.getByText(/Waiting for approval/)).not.toBeNull();
    });

    it('renders cancellation metadata for a cancelled todo', () => {
        const cancelled = {...openTodo, status: 'cancelled' as const, completed_at: Date.UTC(2024, 0, 3), completed_by: 'finisher'};
        render(<TodoItem todo={cancelled} canWrite={true} siteURL='' locale='en' users={users} t={getTranslator('en')} {...handlers}/>);

        expect(screen.getByText(/Cancelled by @maria/)).not.toBeNull();
        expect(screen.queryByText(/Completed by @maria/)).toBeNull();
    });

    it('shows a bot tag for a bot assignee', () => {
        const bot: UserProfile = {id: 'bot-1', username: 'release-bot', first_name: '', last_name: '', nickname: '', is_bot: true};
        render(<TodoItem todo={{...openTodo, assignee_id: bot.id}} canWrite={true} siteURL='' locale='en' users={{...users, [bot.id]: bot}} t={getTranslator('en')} {...handlers}/>);

        expect(screen.getByText('BOT').classList.contains('shared-todo-bot-tag')).toBe(true);
    });

    it('falls back to the open status details for an unknown status', () => {
        const unknownStatus = {...openTodo, status: 'future' as Todo['status']};
        render(<TodoItem todo={unknownStatus} canWrite={true} siteURL='' locale='en' users={users} t={getTranslator('en')} {...handlers}/>);

        expect(screen.getByRole('button', {name: 'Planned'})).not.toBeNull();
    });

    it('leaves edit mode and reports a revision conflict', async () => {
        const onEdit = jest.fn().mockRejectedValue(new ApiError('Revision mismatch', 409, 'revision_mismatch', {...openTodo, revision: 4}));
        const onError = jest.fn();
        render(<TodoItem todo={openTodo} canWrite={true} siteURL='' locale='en' users={users} t={getTranslator('en')} {...handlers} onEdit={onEdit} onError={onError}/>);
        fireEvent.click(screen.getByRole('button', {name: 'Todo actions'}));
        fireEvent.click(screen.getByRole('menuitem', {name: 'Edit'}));
        fireEvent.change(screen.getByRole('textbox', {name: 'Description'}), {target: {value: 'New notes'}});
        fireEvent.click(screen.getByRole('button', {name: 'Save'}));

        await waitFor(() => expect(onError).toHaveBeenCalledWith('This todo was changed meanwhile; showing the current version'));
        expect(screen.queryByRole('button', {name: 'Save'})).toBeNull();
    });

    it('sets the status against the revision seen when the menu opened', () => {
        const onSetStatus = jest.fn();
        const {rerender} = render(<TodoItem todo={openTodo} canWrite={true} siteURL='' locale='en' users={users} t={getTranslator('en')} {...handlers} onSetStatus={onSetStatus}/>);
        fireEvent.click(screen.getByRole('button', {name: 'Planned'}));
        fireEvent.click(screen.getByRole('option', {name: /Blocked/}));
        fireEvent.change(screen.getByRole('textbox', {name: 'Reason'}), {target: {value: 'Waiting for review'}});

        // Somebody else changes the todo while the prompt is open.
        rerender(<TodoItem todo={{...openTodo, description: 'Changed elsewhere', revision: 4}} canWrite={true} siteURL='' locale='en' users={users} t={getTranslator('en')} {...handlers} onSetStatus={onSetStatus}/>);
        fireEvent.click(screen.getByRole('button', {name: 'Confirm'}));

        expect(onSetStatus).toHaveBeenCalledWith(expect.objectContaining({id: openTodo.id, revision: 3}), 'blocked', 'Waiting for review');
    });

    it('reports a revision conflict on a status change and closes the menu', async () => {
        const onSetStatus = jest.fn().mockRejectedValue(new ApiError('Revision mismatch', 409, 'revision_mismatch', {...openTodo, revision: 4}));
        const onError = jest.fn();
        render(<TodoItem todo={openTodo} canWrite={true} siteURL='' locale='en' users={users} t={getTranslator('en')} {...handlers} onSetStatus={onSetStatus} onError={onError}/>);
        fireEvent.click(screen.getByRole('button', {name: 'Planned'}));
        fireEvent.click(screen.getByRole('option', {name: 'Done'}));

        await waitFor(() => expect(onError).toHaveBeenCalledWith('This todo was changed meanwhile; showing the current version'));
        expect(screen.queryByRole('listbox', {name: 'Status'})).toBeNull();
        await waitFor(() => expect(document.activeElement).toBe(screen.getByRole('button', {name: 'Planned'})));
    });
});
