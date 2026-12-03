import React, {useEffect, useMemo, useRef, useState} from 'react';

import {ApiClient} from '../client';
import type {Translator} from '../i18n';
import {displayName} from '../selectors';
import {canBeSubtaskOf} from '../tree';
import type {Todo, UpdateTodoInput, UserProfile} from '../types';
import {AssigneePicker} from './AssigneePicker';
import {AutoTextarea} from './AutoTextarea';
import {Markdown} from './Markdown';
import {TodoPicker} from './TodoPicker';
import {UserChip} from './UserChip';

interface Props {
    todo: Todo;
    canWrite: boolean;
    siteURL: string;
    locale?: string;
    users: Record<string, UserProfile | undefined>;
    t: Translator;
    todos?: Todo[];
    depth?: number;
    hasChildren?: boolean;
    collapsed?: boolean;
    assignedView?: boolean;
    parentMessage?: string;
    onToggleCollapse?: () => void;
    onToggle: (todo: Todo) => Promise<void> | void;
    onEdit: (todo: Todo, input: UpdateTodoInput) => Promise<void> | void;
    onAssign: (todo: Todo, assigneeId: string) => Promise<void> | void;
    onDelete: (todo: Todo) => Promise<void> | void;
    onAddSubtask?: (todo: Todo) => void;
    onSetParent?: (todo: Todo, parentId: string) => Promise<void> | void;
    onError: (message: string) => void;
}

type PickerMode = 'assignee' | 'add-existing' | 'make-parent' | '';

function errorMessage(error: unknown): string {
    return error instanceof Error ? error.message : String(error);
}

export function TodoItem({
    todo,
    canWrite,
    siteURL,
    locale,
    users,
    t,
    todos = [],
    depth = 0,
    hasChildren = false,
    collapsed = false,
    assignedView = false,
    parentMessage,
    onToggleCollapse,
    onToggle,
    onEdit,
    onAssign,
    onDelete,
    onAddSubtask,
    onSetParent,
    onError,
}: Props): React.ReactElement {
    const [menuOpen, setMenuOpen] = useState(false);
    const [editing, setEditing] = useState(false);
    const [pickerMode, setPickerMode] = useState<PickerMode>('');
    const [fullTodos, setFullTodos] = useState<Todo[] | null>(null);
    const [confirmingDelete, setConfirmingDelete] = useState(false);
    const [message, setMessage] = useState(todo.message);
    const [description, setDescription] = useState(todo.description ?? '');
    const [autoComplete, setAutoComplete] = useState(Boolean(todo.auto_complete));
    const [editBaseline, setEditBaseline] = useState({message: todo.message, description: todo.description ?? '', autoComplete: Boolean(todo.auto_complete)});
    const [busy, setBusy] = useState(false);
    const client = useMemo(() => new ApiClient(siteURL), [siteURL]);
    const done = todo.status === 'done';
    const canManageTree = canWrite && Boolean(onSetParent) && todos.length > 0;

    useEffect(() => {
        if (!editing) {
            setMessage(todo.message);
            setDescription(todo.description ?? '');
            setAutoComplete(Boolean(todo.auto_complete));
            setEditBaseline({message: todo.message, description: todo.description ?? '', autoComplete: Boolean(todo.auto_complete)});
        }
    }, [editing, todo.auto_complete, todo.description, todo.message]);

    const userLabel = (id: string | undefined): string => {
        if (!id) {
            return t('someone');
        }
        const user = users[id];
        return user?.username ? `@${user.username}` : displayName(user, t('someone'));
    };
    const formatDate = (timestamp: number | undefined) => timestamp ? new Date(timestamp).toLocaleString(locale) : '';
    // One request at a time per todo. The ref, unlike the busy state, also stops the keyboard
    // paths (Enter in the editor or a picker), which disabled buttons do not cover.
    const inFlight = useRef(false);
    const run = async (operation: () => Promise<void> | void) => {
        if (inFlight.current) {
            return;
        }
        inFlight.current = true;
        setBusy(true);
        try {
            await operation();
            setMenuOpen(false);
            setPickerMode('');
        } catch (error) {
            onError(errorMessage(error));
        } finally {
            inFlight.current = false;
            setBusy(false);
        }
    };
    const save = () => {
        const trimmedMessage = message.trim();
        const trimmedDescription = description.trim();
        if (!trimmedMessage) {
            onError(t('requiredMessage'));
            return;
        }
        const input: UpdateTodoInput = {};
        if (trimmedMessage !== editBaseline.message) {
            input.message = trimmedMessage;
        }
        if (trimmedDescription !== editBaseline.description) {
            input.description = trimmedDescription;
        }
        if (todo.subtask_count > 0 && autoComplete !== editBaseline.autoComplete) {
            input.auto_complete = autoComplete;
        }
        if (!Object.keys(input).length) {
            setEditing(false);
            return;
        }
        void run(async () => {
            await onEdit(todo, input);
            setEditing(false);
        });
    };
    const cancelEdit = () => {
        setMessage(todo.message);
        setDescription(todo.description ?? '');
        setAutoComplete(Boolean(todo.auto_complete));
        setEditing(false);
    };
    const beginEdit = () => {
        const baseline = {message: todo.message, description: todo.description ?? '', autoComplete: Boolean(todo.auto_complete)};
        setMessage(baseline.message);
        setDescription(baseline.description);
        setAutoComplete(baseline.autoComplete);
        setEditBaseline(baseline);
        setEditing(true);
        setMenuOpen(false);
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
    const openPicker = (mode: PickerMode) => {
        setPickerMode(mode);
        setMenuOpen(false);
    };
    // The tree pickers judge every choice against the channel's full list: with completed todos
    // hidden, the visible list misses the done links of a chain and would offer cycles.
    // Only the latest opening's answer counts: a slower answer for a picker that was closed or
    // reopened since must not replace the list or close the newer one.
    const pickerRequest = useRef(0);
    // Leaving the tree pickers (closing, or opening the assignee picker) also retires their
    // request, so its late failure cannot close whatever is open now.
    useEffect(() => {
        if (pickerMode !== 'add-existing' && pickerMode !== 'make-parent') {
            pickerRequest.current++;
        }
    }, [pickerMode]);
    const openTreePicker = (mode: 'add-existing' | 'make-parent') => {
        openPicker(mode);
        setFullTodos(null);
        const request = ++pickerRequest.current;
        client.getTodos(todo.channel_id, true).then(
            (response) => {
                if (request === pickerRequest.current) {
                    setFullTodos(response.todos);
                }
            },
            (error) => {
                if (request === pickerRequest.current) {
                    setPickerMode('');
                    onError(errorMessage(error));
                }
            },
        );
    };
    const excludedIds = useMemo(() => {
        const excluded = new Set<string>();
        if (!fullTodos || (pickerMode !== 'add-existing' && pickerMode !== 'make-parent')) {
            return excluded;
        }
        const visible = new Set(todos.map((candidate) => candidate.id));
        for (const candidate of fullTodos) {
            const allowed = pickerMode === 'add-existing' ?
                canBeSubtaskOf(fullTodos, candidate.id, todo.id) :
                canBeSubtaskOf(fullTodos, todo.id, candidate.id);
            if (!allowed || !visible.has(candidate.id)) {
                excluded.add(candidate.id);
            }
        }
        return excluded;
    }, [fullTodos, pickerMode, todo.id, todos]);

    return (
        <article
            className={`shared-todo-item${done ? ' shared-todo-item--done' : ''}`}
            style={{paddingLeft: 16 + Math.min(depth, 9) * 16}}
        >
            <span className='shared-todo-item__tree-control'>
                {hasChildren ? (
                    <button
                        type='button'
                        className='shared-todo-item__chevron'
                        aria-label={collapsed ? t('expandSubtasks') : t('collapseSubtasks')}
                        aria-expanded={!collapsed}
                        onClick={onToggleCollapse}
                    >
                        {collapsed ? '›' : '⌄'}
                    </button>
                ) : null}
            </span>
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
                        {todo.subtask_count > 0 && (
                            <label className='shared-todo-auto-option'>
                                <input type='checkbox' checked={autoComplete} onChange={(event) => setAutoComplete(event.target.checked)}/>
                                {t('autoComplete')}
                            </label>
                        )}
                        <div className='shared-todo-form__actions'>
                            <button type='button' onClick={cancelEdit}>{t('cancel')}</button>
                            <button type='button' className='primary' disabled={busy} onClick={save}>{t('save')}</button>
                        </div>
                    </div>
                ) : (
                    <>
                        <div className='shared-todo-item__title-row'>
                            <Markdown className='shared-todo-item__message' text={todo.message} siteURL={siteURL}/>
                            {todo.subtask_count > 0 && <span className='shared-todo-progress'>{todo.subtask_done_count}/{todo.subtask_count}</span>}
                            {todo.auto_complete && <span className='shared-todo-auto-chip' title={t('autoComplete')}>{t('auto')}</span>}
                        </div>
                        {todo.description && (
                            <Markdown className='shared-todo-item__description' text={todo.description} siteURL={siteURL}/>
                        )}
                        {todo.post_permalink && <a className='shared-todo-item__permalink' href={todo.post_permalink}>{t('permalink')}</a>}
                        {assignedView && todo.parent_id && <div className='shared-todo-subtask-marker'>↳ {parentMessage || t('subtask')}</div>}
                        <div className='shared-todo-item__chips'>
                            <UserChip
                                user={todo.assignee_id ? users[todo.assignee_id] : undefined}
                                userId={todo.assignee_id}
                                siteURL={siteURL}
                                t={t}
                                disabled={!canWrite || busy}
                                onClick={() => setPickerMode((mode) => mode === 'assignee' ? '' : 'assignee')}
                            />
                            {pickerMode === 'assignee' && (
                                <AssigneePicker
                                    channelId={todo.channel_id}
                                    client={client}
                                    t={t}
                                    onClose={() => setPickerMode('')}
                                    onSelect={(user) => void run(() => onAssign(todo, user?.id ?? ''))}
                                />
                            )}
                        </div>
                        <div className='shared-todo-item__meta'>
                            {done ? t('completedBy', {user: userLabel(todo.completed_by), date: formatDate(todo.completed_at)}) : t('createdBy', {user: userLabel(todo.creator_id), date: formatDate(todo.create_at)})}
                            {done && todo.auto_completed && <span className='shared-todo-auto-completed'> · {t('closedAutomatically')}</span>}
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
                                    <button type='button' role='menuitem' disabled={!canWrite || busy} onClick={beginEdit}>{t('edit')}</button>
                                    <button type='button' role='menuitem' disabled={!canWrite || busy} onClick={() => openPicker('assignee')}>{t('assign')}</button>
                                    {todo.assignee_id && <button type='button' role='menuitem' disabled={!canWrite || busy} onClick={() => void run(() => onAssign(todo, ''))}>{t('unassign')}</button>}
                                    {canWrite && onAddSubtask && <button type='button' role='menuitem' disabled={busy} onClick={() => { onAddSubtask(todo); setMenuOpen(false); }}>{t('addSubtask')}</button>}
                                    {canManageTree && <button type='button' role='menuitem' disabled={busy} onClick={() => openTreePicker('add-existing')}>{t('addExistingSubtask')}</button>}
                                    {canManageTree && <button type='button' role='menuitem' disabled={busy} onClick={() => openTreePicker('make-parent')}>{t('makeSubtaskOf')}</button>}
                                    {canWrite && onSetParent && todo.parent_id && <button type='button' role='menuitem' disabled={busy} onClick={() => void run(() => onSetParent(todo, ''))}>{t('moveTopLevel')}</button>}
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
                    {(pickerMode === 'add-existing' || pickerMode === 'make-parent') && !fullTodos && (
                        <div className='shared-todo-picker shared-todo-todo-picker' role='status'>{t('loading')}</div>
                    )}
                    {(pickerMode === 'add-existing' || pickerMode === 'make-parent') && fullTodos && (
                        <TodoPicker
                            todos={fullTodos}
                            excludedIds={excludedIds}
                            t={t}
                            onClose={() => setPickerMode('')}
                            onSelect={(selected) => void run(() => pickerMode === 'add-existing' ? onSetParent?.(selected, todo.id) : onSetParent?.(todo, selected.id))}
                        />
                    )}
                </div>
            )}
        </article>
    );
}
