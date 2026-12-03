import React from 'react';
import {fireEvent, render, screen} from '@testing-library/react';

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
    create_at: Date.UTC(2024, 0, 2),
    update_at: Date.UTC(2024, 0, 2),
    can_delete: false,
    subtask_count: 0,
    subtask_done_count: 0,
};

const handlers = {
    onToggle: jest.fn(),
    onEdit: jest.fn(),
    onAssign: jest.fn(),
    onDelete: jest.fn(),
    onAddSubtask: jest.fn(),
    onSetParent: jest.fn(),
    onError: jest.fn(),
};

describe('TodoItem', () => {
    it('renders an open todo and hides delete without can_delete', () => {
        render(<TodoItem todo={openTodo} canWrite={true} siteURL='' locale='en' users={users} t={getTranslator('en')} {...handlers}/>);
        expect(screen.getByText('Ship the release')).not.toBeNull();
        expect(screen.getByText('Check the notes')).not.toBeNull();
        fireEvent.click(screen.getByRole('button', {name: 'Todo actions'}));
        expect(screen.queryByText('Delete')).toBeNull();
        expect(screen.getByRole('checkbox', {name: 'Complete todo'})).not.toBeNull();
    });

    it('renders completion metadata and a reopen checkbox for a done todo', () => {
        const done = {...openTodo, status: 'done' as const, completed_at: Date.UTC(2024, 0, 3), completed_by: 'finisher'};
        const {container} = render(<TodoItem todo={done} canWrite={true} siteURL='' locale='en' users={users} t={getTranslator('en')} {...handlers}/>);
        expect(screen.getByText(/Completed by @maria/)).not.toBeNull();
        expect(screen.getByRole('checkbox', {name: 'Reopen todo'})).not.toBeNull();
        expect(container.querySelector('.shared-todo-item--done')).not.toBeNull();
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
        expect(onEdit).toHaveBeenCalledWith(openTodo, {description: 'New notes'});
    });

    it('sends auto_complete only for a todo with subtasks', () => {
        const onEdit = jest.fn();
        const parent = {...openTodo, subtask_count: 2, subtask_done_count: 1};
        render(<TodoItem todo={parent} canWrite={true} siteURL='' locale='en' users={users} t={getTranslator('en')} {...handlers} onEdit={onEdit}/>);
        fireEvent.click(screen.getByRole('button', {name: 'Todo actions'}));
        fireEvent.click(screen.getByRole('menuitem', {name: 'Edit'}));
        fireEvent.click(screen.getByRole('checkbox', {name: 'Close when all subtasks are done'}));
        fireEvent.click(screen.getByRole('button', {name: 'Save'}));
        expect(onEdit).toHaveBeenCalledWith(parent, {auto_complete: true});
    });
});
