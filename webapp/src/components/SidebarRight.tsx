import React, {useEffect, useMemo, useRef, useState} from 'react';
import {useDispatch, useSelector, useStore} from 'react-redux';
import type {Dispatch} from 'redux';

import {
    assignedFailed,
    channelFailed,
    closeAddForm,
    dismissError,
    openAddForm,
    setShowCompleted,
    setTab,
    todoDeleted,
    todoUpserted,
    type PluginAction,
} from '../actions';
import {ApiClient, ApiError} from '../client';
import {loadAssigned, loadChannel, loadUsers, refreshAssignedIfShown, refreshChannelIfShown} from '../data';
import {getTranslator} from '../i18n';
import {selectCurrentChannelId, selectCurrentUser, selectPluginState, selectSiteURL} from '../selectors';
import {isActive} from '../status';
import {buildTodoTree, type TodoTreeNode} from '../tree';
import type {AssignedTodo, CreateTodoInput, RootState, Todo, TodoStatus, UpdateTodoInput, UserProfile} from '../types';
import {AddTodoForm} from './AddTodoForm';
import {firstLine} from './TodoPicker';
import {TodoItem} from './TodoItem';

const errorText = (error: unknown) => error instanceof Error ? error.message : String(error);

export function SidebarRight(): React.ReactElement {
    const dispatch = useDispatch<Dispatch<PluginAction>>();
    const store = useStore<RootState>();
    const plugin = useSelector(selectPluginState);
    const channelId = useSelector(selectCurrentChannelId);
    const currentUser = useSelector(selectCurrentUser);
    const currentUserId = useSelector((state: RootState) => state.entities.users.currentUserId);
    const siteURL = useSelector(selectSiteURL);
    const channel = useSelector((state: RootState) => state.entities.channels.channels[channelId]);
    const hostProfiles = useSelector((state: RootState) => state.entities.users.profiles);
    const currentTeamId = useSelector((state: RootState) => state.entities.teams.currentTeamId);
    const currentTeamName = useSelector((state: RootState) => state.entities.teams.teams[currentTeamId]?.name ?? '');
    const client = useMemo(() => new ApiClient(siteURL), [siteURL]);
    const locale = currentUser?.locale;
    const t = useMemo(() => getTranslator(locale), [locale]);
    const list = plugin.channels[channelId];
    const users = useMemo<Record<string, UserProfile | undefined>>(() => ({...plugin.users, ...hostProfiles}), [hostProfiles, plugin.users]);
    const [collapsedIds, setCollapsedIds] = useState<Set<string>>(() => new Set());
    const previousChannelId = useRef(channelId);

    useEffect(() => {
        if (previousChannelId.current !== channelId) {
            previousChannelId.current = channelId;
            if (plugin.addForm.open) {
                dispatch(closeAddForm());
            }
        }
    }, [channelId, dispatch, plugin.addForm.open]);

    useEffect(() => {
        void loadChannel(dispatch, client, channelId, plugin.showCompleted);
    }, [channelId, client, dispatch, plugin.showCompleted]);

    useEffect(() => {
        // After a failure, wait for the user to dismiss the error (the retry) instead of
        // requesting again at once, in a loop, for as long as the tab is open.
        if (plugin.rhsTab === 'assigned' && !plugin.assigned.loaded && !plugin.assigned.loading && !plugin.assigned.error) {
            void loadAssigned(dispatch, client, false);
        }
    }, [client, dispatch, plugin.assigned.error, plugin.assigned.loaded, plugin.assigned.loading, plugin.rhsTab]);

    const visibleTodos = useMemo(
        () => plugin.rhsTab === 'channel' ? (list?.todos ?? []) : plugin.assigned.todos,
        [list?.todos, plugin.assigned.todos, plugin.rhsTab],
    );
    const directMessageUserId = useMemo(() => {
        if (channel?.type !== 'D' || !currentUserId) {
            return '';
        }
        const ids = channel.name.split('__');
        if (ids.length !== 2) {
            return '';
        }
        if (ids[0] === ids[1]) {
            return ids[0] ?? '';
        }
        return ids.find((id) => id !== currentUserId) ?? '';
    }, [channel?.name, channel?.type, currentUserId]);
    const missingUserIds = useMemo(() => {
        const ids = visibleTodos.flatMap((todo) => [todo.creator_id, todo.assignee_id ?? '', todo.completed_by ?? '']);
        if (directMessageUserId) {
            ids.push(directMessageUserId);
        }
        return [...new Set(ids.filter((id) => id && !users[id]))];
    }, [directMessageUserId, users, visibleTodos]);
    const missingKey = missingUserIds.join(',');
    useEffect(() => {
        if (missingKey) {
            void loadUsers(dispatch, client, missingKey.split(','));
        }
    }, [client, dispatch, missingKey]);

    // These run after an await: they read the store as it is then, not the render's snapshot.
    const refreshAfterMutation = async (changedChannelId: string) => {
        const root = store.getState();
        await Promise.all([
            refreshChannelIfShown(dispatch, client, root, changedChannelId),
            refreshAssignedIfShown(dispatch, client, root),
        ]);
    };
    // Show the server's answer at once, then refetch: the change may also have completed or
    // reopened parents, which only the full list carries.
    const applyAndRefresh = async (updated: Todo) => {
        dispatch(todoUpserted(updated, selectPluginState(store.getState()).showCompleted));
        await refreshAfterMutation(updated.channel_id);
    };
    // Writes that send the revision the user saw: when the todo changed meanwhile, show the
    // current version before passing the error on (the item tells the user why).
    const refreshOnConflict = async (todo: Todo, write: () => Promise<Todo>) => {
        try {
            await applyAndRefresh(await write());
        } catch (error) {
            if (error instanceof ApiError && error.code === 'revision_mismatch') {
                await refreshAfterMutation(todo.channel_id);
            }
            throw error;
        }
    };
    const onSetStatus = (todo: Todo, status: TodoStatus, blockedReason?: string) =>
        refreshOnConflict(todo, () => client.setStatus(todo.channel_id, todo.id, status, blockedReason, todo.revision));
    const onEdit = (todo: Todo, input: UpdateTodoInput) =>
        refreshOnConflict(todo, () => client.editTodo(todo.channel_id, todo.id, input));
    const onAssign = async (todo: Todo, assigneeId: string) => {
        await applyAndRefresh(await client.assignTodo(todo.channel_id, todo.id, assigneeId));
    };
    const onDelete = async (todo: Todo) => {
        await client.deleteTodo(todo.channel_id, todo.id);
        dispatch(todoDeleted(todo.channel_id, todo.id));
        await refreshAfterMutation(todo.channel_id);
    };
    const onSetParent = async (todo: Todo, parentId: string) => {
        await applyAndRefresh(await client.setParent(todo.channel_id, todo.id, parentId));
    };
    const onItemError = (target: string, message: string) => {
        if (target === 'assigned') {
            dispatch(assignedFailed(message));
        } else {
            dispatch(channelFailed(target, message));
        }
    };
    const onCreate = async (input: CreateTodoInput) => {
        try {
            await applyAndRefresh(await client.createTodo(channelId, input));
        } catch (error) {
            throw new Error(errorText(error));
        }
    };
    const toggleCollapsed = (todoId: string) => setCollapsedIds((current) => {
        const next = new Set(current);
        if (next.has(todoId)) {
            next.delete(todoId);
        } else {
            next.add(todoId);
        }
        return next;
    });

    const channelTodos = useMemo(
        () => (list?.todos ?? []).filter((todo) => plugin.showCompleted || isActive(todo)),
        [list?.todos, plugin.showCompleted],
    );
    const tree = useMemo(() => buildTodoTree(channelTodos), [channelTodos]);
    const parentTodo = list?.todos.find((todo) => todo.id === plugin.addForm.parent_id);
    // "Add todo" on another post starts a new draft (the form keeps its own state, so it must
    // remount); changing only the parent keeps what was typed.
    const addFormKey = `${plugin.addForm.post_id}\n${plugin.addForm.prefillMessage}`;
    const sharedItemProps = {siteURL, locale, users, t, onSetStatus, onEdit, onAssign, onDelete};
    const directMessageUser = directMessageUserId ? users[directMessageUserId] : undefined;
    const directMessageFallback = channel?.display_name?.trim() ?? '';
    const directMessageSubtitle = !currentUserId ? '' :
        (directMessageUser?.username ? `@${directMessageUser.username}` :
            (directMessageFallback && !directMessageFallback.includes('__') ? directMessageFallback : ''));
    const channelSubtitle = channel?.type === 'D' ?
        directMessageSubtitle :
        (channel?.display_name ?? '');
    // Dismissing an error is the retry: a list that never loaded is requested again. (The
    // assigned list's effect does that by itself once its error is cleared.)
    const dismissAndRetry = (target: string) => {
        dispatch(dismissError(target));
        if (target === channelId && !list?.loaded) {
            void loadChannel(dispatch, client, channelId, plugin.showCompleted);
        }
    };
    const renderError = (error: string, target: string) => error && (
        <div className='shared-todo-error' role='alert'>
            <span>{error}</span>
            <button type='button' onClick={() => dismissAndRetry(target)}>{t('dismiss')}</button>
        </div>
    );
    const renderTreeNode = (node: TodoTreeNode): React.ReactNode => {
        const collapsed = collapsedIds.has(node.todo.id);
        return (
            <React.Fragment key={node.todo.id}>
                <TodoItem
                    todo={node.todo}
                    todos={channelTodos}
                    depth={node.depth}
                    hasChildren={node.children.length > 0}
                    collapsed={collapsed}
                    canWrite={Boolean(list?.can_write)}
                    onToggleCollapse={() => toggleCollapsed(node.todo.id)}
                    onAddSubtask={(todo) => {
                        // Expand the parent, or the new subtask would be added out of sight.
                        setCollapsedIds((current) => {
                            const next = new Set(current);
                            next.delete(todo.id);
                            return next;
                        });
                        dispatch(openAddForm('', '', todo.id));
                    }}
                    onSetParent={onSetParent}
                    onError={(message) => onItemError(channelId, message)}
                    {...sharedItemProps}
                />
                {!collapsed && node.children.map(renderTreeNode)}
            </React.Fragment>
        );
    };

    const assignedGroups = plugin.assigned.todos.reduce<Record<string, AssignedTodo[]>>((groups, todo) => {
        (groups[todo.channel_id] ??= []).push(todo);
        return groups;
    }, {});

    return (
        <aside className='shared-todo-sidebar'>
            <header className='shared-todo-header'>
                <div>
                    <h2>{t('title')}</h2>
                    {channelSubtitle && <span>{channelSubtitle}</span>}
                </div>
                {plugin.rhsTab === 'channel' && list?.can_write && (
                    <button type='button' className='shared-todo-primary' aria-label={t('addTodo')} onClick={() => dispatch(openAddForm())}>+ {t('addTodo')}</button>
                )}
            </header>
            <div className='shared-todo-tabs' role='tablist'>
                <button type='button' role='tab' aria-selected={plugin.rhsTab === 'channel'} onClick={() => dispatch(setTab('channel'))}>{t('channel')}</button>
                <button type='button' role='tab' aria-selected={plugin.rhsTab === 'assigned'} onClick={() => dispatch(setTab('assigned'))}>{t('assigned')}</button>
            </div>
            <div className='shared-todo-content'>
                {plugin.rhsTab === 'channel' ? (
                    <>
                        {renderError(list?.error ?? '', channelId)}
                        {plugin.addForm.open && list?.can_write && (
                            <AddTodoForm
                                key={addFormKey}
                                channelId={channelId}
                                siteURL={siteURL}
                                prefillMessage={plugin.addForm.prefillMessage}
                                postId={plugin.addForm.post_id}
                                parentId={plugin.addForm.parent_id}
                                parentMessage={parentTodo ? firstLine(parentTodo.message) : undefined}
                                users={users}
                                t={t}
                                onSubmit={onCreate}
                                onClose={() => dispatch(closeAddForm())}
                                onClearParent={() => dispatch(openAddForm(plugin.addForm.prefillMessage, plugin.addForm.post_id))}
                            />
                        )}
                        {list?.loading && !list.loaded && <div className='shared-todo-state'>{t('loading')}</div>}
                        {!list?.loading && list?.loaded && list.open_count === 0 && <div className='shared-todo-state'>{t('emptyChannel')}</div>}
                        {tree.map(renderTreeNode)}
                        {Boolean(list?.done_count) && (
                            <button
                                type='button'
                                className='shared-todo-completed-toggle'
                                onClick={() => dispatch(setShowCompleted(!plugin.showCompleted))}
                            >
                                {plugin.showCompleted ? t('hideCompleted', {count: list?.done_count ?? 0}) : t('showCompleted', {count: list?.done_count ?? 0})}
                            </button>
                        )}
                    </>
                ) : (
                    <>
                        {renderError(plugin.assigned.error, 'assigned')}
                        {plugin.assigned.loading && !plugin.assigned.loaded && <div className='shared-todo-state'>{t('loading')}</div>}
                        {!plugin.assigned.loading && plugin.assigned.loaded && plugin.assigned.todos.length === 0 && <div className='shared-todo-state'>{t('emptyAssigned')}</div>}
                        {Object.values(assignedGroups).map((todos) => {
                            const first = todos[0];
                            if (!first) {
                                return null;
                            }
                            const teamName = first.team_name || currentTeamName;
                            return (
                                <section className='shared-todo-group' key={first.channel_id}>
                                    <button
                                        type='button'
                                        className='shared-todo-group__header'
                                        onClick={() => window.WebappUtils?.browserHistory.push(`/${teamName}/channels/${first.channel_name}`)}
                                    >
                                        {first.channel_display_name}
                                    </button>
                                    {todos.map((todo) => {
                                        const parent = plugin.assigned.todos.find((candidate) => candidate.id === todo.parent_id) ??
                                            plugin.channels[todo.channel_id]?.todos.find((candidate) => candidate.id === todo.parent_id);
                                        return (
                                            <TodoItem
                                                key={todo.id}
                                                todo={todo}
                                                assignedView={true}
                                                parentMessage={parent ? firstLine(parent.message) : undefined}
                                                canWrite={todo.can_write}
                                                onError={(message) => onItemError('assigned', message)}
                                                {...sharedItemProps}
                                            />
                                        );
                                    })}
                                </section>
                            );
                        })}
                    </>
                )}
            </div>
        </aside>
    );
}

export default SidebarRight;
