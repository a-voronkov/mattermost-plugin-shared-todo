import React, {useMemo, useState} from 'react';

import {ApiClient} from '../client';
import type {Translator} from '../i18n';
import {displayName} from '../selectors';
import type {Todo, UserProfile} from '../types';
import {AssigneePicker} from './AssigneePicker';
import {AutoTextarea} from './AutoTextarea';
import {Markdown} from './Markdown';
import {UserChip} from './UserChip';

interface Props {
    todo: Todo;
    canWrite: boolean;
    siteURL: string;
    locale?: string;
    users: Record<string, UserProfile | undefined>;
    t: Translator;
    onToggle: (todo: Todo) => Promise<void> | void;
    onEdit: (todo: Todo, message: string, description: string) => Promise<void> | void;
    onAssign: (todo: Todo, assigneeId: string) => Promise<void> | void;
    onDelete: (todo: Todo) => Promise<void> | void;
    onError: (message: string) => void;
}

function errorMessage(error: unknown): string {
    return error instanceof Error ? error.message : String(error);
}

export function TodoItem({todo, canWrite, siteURL, locale, users, t, onToggle, onEdit, onAssign, onDelete, onError}: Props): React.ReactElement {
    const [menuOpen, setMenuOpen] = useState(false);
    const [editing, setEditing] = useState(false);
    const [picking, setPicking] = useState(false);
    const [confirmingDelete, setConfirmingDelete] = useState(false);
    const [message, setMessage] = useState(todo.message);
    const [description, setDescription] = useState(todo.description ?? '');
    const [busy, setBusy] = useState(false);
    const client = useMemo(() => new ApiClient(siteURL), [siteURL]);
    const done = todo.status === 'done';

    const userLabel = (id: string | undefined): string => {
        if (!id) {
            return t('someone');
        }
        const user = users[id];
        return user?.username ? `@${user.username}` : displayName(user, t('someone'));
    };
    const formatDate = (timestamp: number | undefined) => timestamp ? new Date(timestamp).toLocaleString(locale) : '';
    const run = async (operation: () => Promise<void> | void) => {
        setBusy(true);
        try {
            await operation();
            setMenuOpen(false);
            setPicking(false);
        } catch (error) {
            onError(errorMessage(error));
        } finally {
            setBusy(false);
        }
    };
    const save = () => {
        const trimmed = message.trim();
        if (!trimmed) {
            onError(t('requiredMessage'));
            return;
        }
        void run(async () => {
            await onEdit(todo, trimmed, description.trim());
            setEditing(false);
        });
    };
    const cancelEdit = () => {
        setMessage(todo.message);
        setDescription(todo.description ?? '');
        setEditing(false);
    };
    const editKeyDown = (event: React.KeyboardEvent<HTMLTextAreaElement>) => {
        if (event.key === 'Escape') {
            event.preventDefault();
            cancelEdit();
        } else if (event.key === 'Enter' && !event.shiftKey) {
            event.preventDefault();
            save();
        }
    };

    return (
        <article className={`shared-todo-item${done ? ' shared-todo-item--done' : ''}`}>
            <input
                className='shared-todo-item__checkbox'
                type='checkbox'
                checked={done}
                disabled={!canWrite || busy}
                aria-label={done ? t('reopen') : t('complete')}
                onChange={() => void run(() => onToggle(todo))}
            />
            <div className='shared-todo-item__body'>
                {editing ? (
                    <div className='shared-todo-edit'>
                        <AutoTextarea autoFocus={true} value={message} maxLength={4000} aria-label={t('message')} onChange={(event) => setMessage(event.target.value)} onKeyDown={editKeyDown}/>
                        <AutoTextarea value={description} maxLength={16000} aria-label={t('description')} onChange={(event) => setDescription(event.target.value)} onKeyDown={editKeyDown}/>
                        <div className='shared-todo-form__actions'>
                            <button type='button' onClick={cancelEdit}>{t('cancel')}</button>
                            <button type='button' className='primary' disabled={busy} onClick={save}>{t('save')}</button>
                        </div>
                    </div>
                ) : (
                    <>
                        <Markdown className='shared-todo-item__message' text={todo.message} siteURL={siteURL}/>
                        {todo.description && <Markdown className='shared-todo-item__description' text={todo.description} siteURL={siteURL}/>}
                        {todo.post_permalink && <a className='shared-todo-item__permalink' href={todo.post_permalink}>{t('permalink')}</a>}
                        <div className='shared-todo-item__chips'>
                            <UserChip
                                user={todo.assignee_id ? users[todo.assignee_id] : undefined}
                                userId={todo.assignee_id}
                                siteURL={siteURL}
                                t={t}
                                disabled={!canWrite || busy}
                                onClick={() => setPicking((open) => !open)}
                            />
                            {picking && (
                                <AssigneePicker
                                    channelId={todo.channel_id}
                                    client={client}
                                    t={t}
                                    onClose={() => setPicking(false)}
                                    onSelect={(user) => void run(() => onAssign(todo, user?.id ?? ''))}
                                />
                            )}
                        </div>
                        <div className='shared-todo-item__meta'>
                            {done ? t('completedBy', {user: userLabel(todo.completed_by), date: formatDate(todo.completed_at)}) : t('createdBy', {user: userLabel(todo.creator_id), date: formatDate(todo.create_at)})}
                        </div>
                    </>
                )}
            </div>
            {!editing && (
                <div className='shared-todo-menu-wrap'>
                    <button type='button' className='shared-todo-item__dots' aria-label={t('actions')} aria-expanded={menuOpen} onClick={() => setMenuOpen((open) => !open)}>⋮</button>
                    {menuOpen && (
                        <div className='shared-todo-menu' role='menu'>
                            {!confirmingDelete && (
                                <>
                                    <button type='button' role='menuitem' disabled={!canWrite || busy} onClick={() => { setEditing(true); setMenuOpen(false); }}>{t('edit')}</button>
                                    <button type='button' role='menuitem' disabled={!canWrite || busy} onClick={() => { setPicking(true); setMenuOpen(false); }}>{t('assign')}</button>
                                    {todo.assignee_id && <button type='button' role='menuitem' disabled={!canWrite || busy} onClick={() => void run(() => onAssign(todo, ''))}>{t('unassign')}</button>}
                                    {todo.can_delete && <button type='button' role='menuitem' className='danger' disabled={!canWrite || busy} onClick={() => setConfirmingDelete(true)}>{t('delete')}</button>}
                                </>
                            )}
                            {confirmingDelete && (
                                <div className='shared-todo-delete-confirm'>
                                    <span>{t('deleteQuestion')}</span>
                                    <button type='button' disabled={busy} onClick={() => setConfirmingDelete(false)}>{t('cancel')}</button>
                                    <button type='button' className='danger' disabled={busy} onClick={() => void run(() => onDelete(todo))}>{t('confirmDelete')}</button>
                                </div>
                            )}
                        </div>
                    )}
                </div>
            )}
        </article>
    );
}
