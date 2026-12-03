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
};

const handlers = {
    onToggle: jest.fn(),
    onEdit: jest.fn(),
    onAssign: jest.fn(),
    onDelete: jest.fn(),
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
});
