import React, {useEffect, useMemo, useRef, useState} from 'react';

import {ApiClient, ApiError} from '../client';
import type {TranslationKey, Translator} from '../i18n';
import {displayName} from '../selectors';
import {isClosed, statuses} from '../status';
import {canBeSubtaskOf} from '../tree';
import type {Todo, TodoStatus, UpdateTodoInput, UserProfile} from '../types';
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
    onSetStatus: (todo: Todo, status: TodoStatus, blockedReason?: string) => Promise<void> | void;
    onEdit: (todo: Todo, input: UpdateTodoInput) => Promise<void> | void;
    onAssign: (todo: Todo, assigneeId: string) => Promise<void> | void;
    onDelete: (todo: Todo) => Promise<void> | void;
    onAddSubtask?: (todo: Todo) => void;
    onSetParent?: (todo: Todo, parentId: string) => Promise<void> | void;
    onError: (message: string) => void;
}

type PickerMode = 'assignee' | 'add-existing' | 'make-parent' | '';

const statusDetails: Record<TodoStatus, {label: TranslationKey; icon: string}> = {
    open: {label: 'statusOpen', icon: '○'},
    in_progress: {label: 'statusInProgress', icon: '◐'},
    blocked: {label: 'statusBlocked', icon: '!'},
    done: {label: 'statusDone', icon: '✓'},
    cancelled: {label: 'statusCancelled', icon: '×'},
};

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
    onSetStatus,
    onEdit,
    onAssign,
    onDelete,
    onAddSubtask,
    onSetParent,
    onError,
}: Props): React.ReactElement {
    const [menuOpen, setMenuOpen] = useState(false);
    const [statusMenuOpen, setStatusMenuOpen] = useState(false);
    const [activeStatusIndex, setActiveStatusIndex] = useState(() => Math.max(0, statuses.indexOf(todo.status)));
    const [blockedPrompt, setBlockedPrompt] = useState(false);
    const [blockedReason, setBlockedReason] = useState(todo.blocked_reason ?? '');
    const [editing, setEditing] = useState(false);
    const [pickerMode, setPickerMode] = useState<PickerMode>('');
    const [fullTodos, setFullTodos] = useState<Todo[] | null>(null);
    const [confirmingDelete, setConfirmingDelete] = useState(false);
    const [message, setMessage] = useState(todo.message);
    const [description, setDescription] = useState(todo.description ?? '');
    const [result, setResult] = useState(todo.result ?? '');
    const [autoComplete, setAutoComplete] = useState(Boolean(todo.auto_complete));
    const [editBaseline, setEditBaseline] = useState({message: todo.message, description: todo.description ?? '', result: todo.result ?? '', autoComplete: Boolean(todo.auto_complete), revision: todo.revision});
    const [busy, setBusy] = useState(false);
    const client = useMemo(() => new ApiClient(siteURL), [siteURL]);
    const closed = isClosed(todo);
    const cancelled = todo.status === 'cancelled';
    const canManageTree = canWrite && Boolean(onSetParent) && todos.length > 0;
    const statusButtonRef = useRef<HTMLButtonElement>(null);
    const statusListRef = useRef<HTMLDivElement>(null);
    const statusWrapperRef = useRef<HTMLDivElement>(null);
    const restoreStatusFocusRef = useRef(false);
    const statusBaseline = useRef<Todo>(todo);
    const currentStatusDetails = statusDetails[todo.status] ?? statusDetails.open;

    useEffect(() => {
        if (!editing) {
            setMessage(todo.message);
            setDescription(todo.description ?? '');
            setResult(todo.result ?? '');
            setAutoComplete(Boolean(todo.auto_complete));
            setEditBaseline({message: todo.message, description: todo.description ?? '', result: todo.result ?? '', autoComplete: Boolean(todo.auto_complete), revision: todo.revision});
        }
    }, [editing, todo.auto_complete, todo.description, todo.message, todo.result, todo.revision]);

    useEffect(() => {
        if (statusMenuOpen && !blockedPrompt) {
            statusListRef.current?.focus();
        }
    }, [blockedPrompt, statusMenuOpen]);

    useEffect(() => {
        if (!statusMenuOpen && !busy && restoreStatusFocusRef.current) {
            restoreStatusFocusRef.current = false;
            statusButtonRef.current?.focus();
        }
    }, [busy, statusMenuOpen]);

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
    const run = async (operation: () => Promise<void> | void, onFailure?: (error: unknown) => void) => {
        if (inFlight.current) {
            return;
        }
        inFlight.current = true;
        setBusy(true);
        const restoreStatusFocus = statusMenuOpen;
        try {
            await operation();
            setMenuOpen(false);
            setStatusMenuOpen(false);
            setBlockedPrompt(false);
            setPickerMode('');
            if (restoreStatusFocus) {
                restoreStatusFocusRef.current = true;
            }
        } catch (error) {
            if (onFailure) {
                onFailure(error);
            } else if (error instanceof ApiError && error.code === 'revision_mismatch') {
                // The list was refreshed with the current version; say why nothing changed.
                setStatusMenuOpen(false);
                setBlockedPrompt(false);
                if (restoreStatusFocus) {
                    restoreStatusFocusRef.current = true;
                }
                onError(t('revisionConflict'));
            } else {
                onError(errorMessage(error));
            }
        } finally {
            inFlight.current = false;
            setBusy(false);
        }
    };
    const save = () => {
        const trimmedMessage = message.trim();
        const trimmedDescription = description.trim();
        const trimmedResult = result.trim();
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
        if (trimmedResult !== editBaseline.result) {
            input.result = trimmedResult;
        }
        if (todo.subtask_count > 0 && autoComplete !== editBaseline.autoComplete) {
            input.auto_complete = autoComplete;
        }
        if (!Object.keys(input).length) {
            setEditing(false);
            return;
        }
        input.expected_revision = editBaseline.revision;
        void run(async () => {
            await onEdit(todo, input);
            setEditing(false);
        }, (error) => {
            if (error instanceof ApiError && error.code === 'revision_mismatch') {
                setEditing(false);
                onError(t('revisionConflict'));
                return;
            }
            onError(errorMessage(error));
        });
    };
    const cancelEdit = () => {
        setMessage(todo.message);
        setDescription(todo.description ?? '');
        setResult(todo.result ?? '');
        setAutoComplete(Boolean(todo.auto_complete));
        setEditing(false);
    };
    const beginEdit = () => {
        const baseline = {message: todo.message, description: todo.description ?? '', result: todo.result ?? '', autoComplete: Boolean(todo.auto_complete), revision: todo.revision};
        setMessage(baseline.message);
        setDescription(baseline.description);
        setResult(baseline.result);
        setAutoComplete(baseline.autoComplete);
        setEditBaseline(baseline);
        setEditing(true);
        setMenuOpen(false);
        setStatusMenuOpen(false);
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
        setStatusMenuOpen(false);
    };
    const closeStatusMenu = () => {
        setStatusMenuOpen(false);
        setBlockedPrompt(false);
        statusButtonRef.current?.focus();
    };
    useEffect(() => {
        if (!statusMenuOpen) {
            return undefined;
        }
        const handleDocumentMouseDown = (event: MouseEvent) => {
            if (!statusWrapperRef.current?.contains(event.target as Node)) {
                setStatusMenuOpen(false);
                setBlockedPrompt(false);
                statusButtonRef.current?.focus();
            }
        };
        document.addEventListener('mousedown', handleDocumentMouseDown);
        return () => document.removeEventListener('mousedown', handleDocumentMouseDown);
    }, [statusMenuOpen]);
    const toggleStatusMenu = () => {
        setMenuOpen(false);
        setPickerMode('');
        setActiveStatusIndex(Math.max(0, statuses.indexOf(todo.status)));
        setBlockedPrompt(false);
        // The choice is made against the todo as it was when the menu opened: a change that
        // arrives meanwhile must come back as a conflict, not be overwritten (as in the edit form).
        statusBaseline.current = todo;
        setStatusMenuOpen((open) => !open);
    };
    const chooseStatus = (status: TodoStatus) => {
        const seen = statusBaseline.current;
        if (status === 'blocked') {
            setBlockedReason(seen.blocked_reason ?? '');
            setBlockedPrompt(true);
            return;
        }
        if (status === seen.status) {
            closeStatusMenu();
            return;
        }
        void run(() => onSetStatus(seen, status));
    };
    const confirmBlocked = () => {
        const seen = statusBaseline.current;
        const reason = blockedReason.trim();
        if (seen.status === 'blocked' && reason === (seen.blocked_reason ?? '').trim()) {
            closeStatusMenu();
            return;
        }
        void run(() => onSetStatus(seen, 'blocked', reason));
    };
    const statusKeyDown = (event: React.KeyboardEvent<HTMLDivElement>) => {
        if (event.key === 'Escape') {
            event.preventDefault();
            closeStatusMenu();
        } else if (event.key === 'ArrowDown') {
            event.preventDefault();
            setActiveStatusIndex((index) => (index + 1) % statuses.length);
        } else if (event.key === 'ArrowUp') {
            event.preventDefault();
            setActiveStatusIndex((index) => (index - 1 + statuses.length) % statuses.length);
        } else if (event.key === 'Home') {
            event.preventDefault();
            setActiveStatusIndex(0);
        } else if (event.key === 'End') {
            event.preventDefault();
            setActiveStatusIndex(statuses.length - 1);
        } else if (event.key === 'Enter' || event.key === ' ') {
            event.preventDefault();
            const status = statuses[activeStatusIndex];
            if (status) {
                chooseStatus(status);
            }
        }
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
            className={`shared-todo-item${closed ? ' shared-todo-item--done' : ''}${cancelled ? ' shared-todo-item--cancelled' : ''}`}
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
            <div ref={statusWrapperRef} className='shared-todo-status-wrap'>
                {canWrite && !editing ? (
                    <button
                        ref={statusButtonRef}
                        type='button'
                        className={`shared-todo-status shared-todo-status--${todo.status}`}
                        disabled={busy}
                        aria-label={t(currentStatusDetails.label)}
                        aria-haspopup='listbox'
                        aria-expanded={statusMenuOpen}
                        aria-controls={`shared-todo-status-menu-${todo.id}`}
                        onClick={toggleStatusMenu}
                    >
                        <span aria-hidden='true'>{currentStatusDetails.icon}</span>
                        <span>{t(currentStatusDetails.label)}</span>
                    </button>
                ) : (
                    <span className={`shared-todo-status shared-todo-status--${todo.status}`}>
                        <span aria-hidden='true'>{currentStatusDetails.icon}</span>
                        <span>{t(currentStatusDetails.label)}</span>
                    </span>
                )}
                {statusMenuOpen && !blockedPrompt && (
                    <div
                        ref={statusListRef}
                        id={`shared-todo-status-menu-${todo.id}`}
                        className='shared-todo-status-menu'
                        role='listbox'
                        aria-label={t('status')}
                        aria-activedescendant={`shared-todo-status-${todo.id}-${statuses[activeStatusIndex]}`}
                        tabIndex={-1}
                        onKeyDown={statusKeyDown}
                    >
                        {statuses.map((status, index) => (
                            <button
                                id={`shared-todo-status-${todo.id}-${status}`}
                                key={status}
                                type='button'
                                role='option'
                                tabIndex={-1}
                                aria-selected={status === todo.status}
                                className={index === activeStatusIndex ? 'active' : ''}
                                onMouseEnter={() => setActiveStatusIndex(index)}
                                onClick={() => chooseStatus(status)}
                            >
                                <span aria-hidden='true'>{statusDetails[status].icon}</span>
                                <span>{t(statusDetails[status].label)}</span>
                            </button>
                        ))}
                    </div>
                )}
                {statusMenuOpen && blockedPrompt && (
                    <div className='shared-todo-blocked-prompt' role='dialog' aria-label={t('statusBlocked')}>
                        <label>
                            <span>{t('reason')}</span>
                            <input
                                autoFocus={true}
                                value={blockedReason}
                                maxLength={1000}
                                aria-label={t('reason')}
                                onChange={(event) => setBlockedReason(event.target.value)}
                                onKeyDown={(event) => {
                                    if (event.key === 'Escape') {
                                        event.preventDefault();
                                        closeStatusMenu();
                                    } else if (event.key === 'Enter' && blockedReason.trim()) {
                                        event.preventDefault();
                                        confirmBlocked();
                                    }
                                }}
                            />
                        </label>
                        <div>
                            <button type='button' onClick={() => setBlockedPrompt(false)}>{t('cancel')}</button>
                            <button type='button' className='primary' disabled={!blockedReason.trim() || busy} onClick={confirmBlocked}>{t('confirm')}</button>
                        </div>
                    </div>
                )}
            </div>
            <div className='shared-todo-item__body'>
                {editing ? (
                    <div className='shared-todo-edit'>
                        <AutoTextarea autoFocus={true} value={message} maxLength={4000} aria-label={t('message')} onChange={(event) => setMessage(event.target.value)} onKeyDown={editKeyDown}/>
                        <AutoTextarea value={description} maxLength={16000} aria-label={t('description')} onChange={(event) => setDescription(event.target.value)} onKeyDown={editKeyDown}/>
                        <AutoTextarea value={result} maxLength={4000} aria-label={t('result')} onChange={(event) => setResult(event.target.value)} onKeyDown={editKeyDown}/>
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
                        {todo.status === 'blocked' && todo.blocked_reason && <div className='shared-todo-item__blocked-reason'><strong>{t('reason')}:</strong> {todo.blocked_reason}</div>}
                        {todo.result && (
                            <div className='shared-todo-item__result'>
                                <strong>{t('result')}:</strong>
                                <Markdown text={todo.result} siteURL={siteURL}/>
                            </div>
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
                            {closed ? t(cancelled ? 'cancelledBy' : 'completedBy', {user: userLabel(todo.completed_by), date: formatDate(todo.completed_at)}) : t('createdBy', {user: userLabel(todo.creator_id), date: formatDate(todo.create_at)})}
                            {closed && todo.auto_completed && <span className='shared-todo-auto-completed'> · {t('closedAutomatically')}</span>}
                        </div>
                    </>
                )}
            </div>
            {!editing && (
                <div className='shared-todo-menu-wrap'>
                    <button type='button' className='shared-todo-item__dots' aria-label={t('actions')} aria-expanded={menuOpen} onClick={() => { setStatusMenuOpen(false); setMenuOpen((open) => !open); }}>⋮</button>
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
