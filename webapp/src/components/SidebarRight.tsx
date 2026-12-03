import React, {useEffect, useMemo, useRef, useState} from 'react';
import {useDispatch, useSelector, useStore} from 'react-redux';
import type {Dispatch} from 'redux';

import {assignedFailed, channelFailed, closeAddForm, closeRecurringForm, dismissError, openAddForm, openRecurringForm, setTab, showRecurring, todoDeleted, todoUpserted, type PluginAction} from '../actions';
import {ApiClient, ApiError} from '../client';
import {loadAssigned, loadChannel, loadRecurring, loadUsers, refreshAssignedIfShown, refreshChannelIfShown, refreshRecurringIfShown} from '../data';
import {getTranslator} from '../i18n';
import {selectCurrentChannelId, selectCurrentUser, selectPluginState, selectSiteURL} from '../selectors';
import {buildTodoTree, type TodoTreeNode} from '../tree';
import {PAGE_SIZE} from '../types';
import type {AssignedTodo, CreateTodoInput, RootState, Series, Todo, TodoStatus, TodoViewStatus, UpdateTodoInput, UserProfile} from '../types';
import {AddButton} from './AddButton';
import {AddTodoForm} from './AddTodoForm';
import {RecurringForm, type RecurringFormInput} from './RecurringForm';
import {RecurringSection} from './RecurringSection';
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
    const recurring = plugin.recurring[channelId];
    const editingSeries = recurring?.series.find((series) => series.id === plugin.recurringForm.seriesId);
    const activeView = list?.active;
    const closedView = list?.closed;
    const users = useMemo<Record<string, UserProfile | undefined>>(() => ({...plugin.users, ...hostProfiles}), [hostProfiles, plugin.users]);
    const [collapsedIds, setCollapsedIds] = useState<Set<string>>(() => new Set());
    const previousChannelId = useRef(channelId);
    const requestedUserIds = useRef(new Set<string>());

    useEffect(() => {
        if (previousChannelId.current !== channelId) {
            previousChannelId.current = channelId;
            if (plugin.addForm.open) {
                dispatch(closeAddForm());
            }
            if (plugin.recurringForm.open) {
                dispatch(closeRecurringForm());
            }
        }
    }, [channelId, dispatch, plugin.addForm.open, plugin.recurringForm.open]);

    useEffect(() => {
        if (recurring?.shown) {
            void loadRecurring(dispatch, client, channelId);
        }
    }, [channelId, client, dispatch, recurring?.shown]);

    useEffect(() => {
        const limit = selectPluginState(store.getState()).channels[channelId]?.active.limit ?? PAGE_SIZE;
        void loadChannel(dispatch, client, channelId, 'active', limit);
    }, [channelId, client, dispatch, store]);

    useEffect(() => {
        if (plugin.rhsTab !== 'completed') {
            return;
        }
        // Reload on every visit: while the tab was not shown, nothing refreshed it (another
        // channel's events are not followed), so what it holds may be stale.
        const view = selectPluginState(store.getState()).channels[channelId]?.closed;
        void loadChannel(dispatch, client, channelId, 'closed', view?.limit ?? PAGE_SIZE);
    }, [channelId, client, dispatch, plugin.rhsTab, store]);

    useEffect(() => {
        // After a failure, wait for the user to dismiss the error (the retry) instead of
        // requesting again at once, in a loop, for as long as the tab is open.
        if (plugin.rhsTab === 'assigned' && !plugin.assigned.loaded && !plugin.assigned.loading && !plugin.assigned.error) {
            void loadAssigned(dispatch, client, false, plugin.assigned.limit);
        }
    }, [client, dispatch, plugin.assigned.error, plugin.assigned.limit, plugin.assigned.loaded, plugin.assigned.loading, plugin.rhsTab]);

    const visibleTodos = useMemo(() => {
        if (plugin.rhsTab === 'assigned') {
            return plugin.assigned.todos;
        }
        if (plugin.rhsTab === 'completed') {
            return closedView?.todos ?? [];
        }
        return activeView?.todos ?? [];
    }, [activeView?.todos, closedView?.todos, plugin.assigned.todos, plugin.rhsTab]);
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
        const ids = visibleTodos.flatMap((todo) => [todo.creator_id, todo.created_via ?? '', todo.assignee_id ?? '', todo.completed_by ?? '']);
        if (recurring?.shown) {
            ids.push(...recurring.series.map((series) => series.assignee_id ?? ''));
        }
        if (directMessageUserId) {
            ids.push(directMessageUserId);
        }
        return [...new Set(ids.filter((id) => id && !users[id] && !requestedUserIds.current.has(id)))];
    }, [directMessageUserId, recurring?.series, recurring?.shown, users, visibleTodos]);
    const missingKey = missingUserIds.join(',');
    // Each user is requested once; after a failed request, the ids may be asked for again
    // (on the next render that needs them), not in a loop.
    const requestUsers = (ids: string[]) => {
        ids.forEach((id) => requestedUserIds.current.add(id));
        void loadUsers(dispatch, client, ids).then((loaded) => {
            if (!loaded) {
                ids.forEach((id) => requestedUserIds.current.delete(id));
            }
        });
    };
    const latestRequestUsers = useRef(requestUsers);
    latestRequestUsers.current = requestUsers;
    useEffect(() => {
        if (missingKey) {
            latestRequestUsers.current(missingKey.split(','));
        }
    }, [missingKey]);
    const onNeedUsers = (ids: string[]) => {
        const missing = [...new Set(ids.filter((id) => id && !users[id] && !requestedUserIds.current.has(id)))];
        if (missing.length) {
            requestUsers(missing);
        }
    };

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
    const applyAndRefresh = async (updated: Todo, created = false) => {
        dispatch(todoUpserted(updated, created));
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
    const onItemError = (target: 'assigned' | TodoViewStatus, message: string) => {
        if (target === 'assigned') {
            dispatch(assignedFailed(message));
        } else {
            dispatch(channelFailed(channelId, target, message));
        }
    };
    const onCreate = async (input: CreateTodoInput) => {
        try {
            await applyAndRefresh(await client.createTodo(channelId, input), true);
        } catch (error) {
            throw new Error(errorText(error));
        }
    };
    // A hidden section is not loaded: it loads when shown, and index.tsx only refreshes shown ones.
    const refreshSeries = async (changedChannelId: string) => {
        await Promise.all([refreshRecurringIfShown(dispatch, client, store.getState(), changedChannelId), refreshAfterMutation(changedChannelId)]);
    };
    const writeSeries = async (series: Series, write: () => Promise<unknown>) => {
        try {
            await write();
            await refreshSeries(series.channel_id);
        } catch (error) {
            if (error instanceof ApiError && (error.code === 'revision_mismatch' || error.code === 'previous_active')) {
                await refreshSeries(series.channel_id);
            }
            throw error;
        }
    };
    const onSaveSeries = async (input: RecurringFormInput) => {
        const form = plugin.recurringForm;
        const id = form.seriesId;
        try {
            let saved: Series;
            if (id) {
                saved = await client.updateSeries(channelId, id, input);
            } else {
                if (!input.message || !input.schedule) {
                    throw new Error(t('requiredMessage'));
                }
                saved = await client.createSeries(channelId, {
                    message: input.message, description: input.description, assignee_id: input.assignee_id,
                    auto_complete: input.auto_complete, schedule: input.schedule,
                });
            }
            // Refreshes a shown section; one shown just below loads itself (one request, not two).
            await refreshSeries(channelId);
            // The saved form is closed here, not by the form: if the user switched tabs meanwhile
            // it is unmounted, and would come back as an empty form inviting a duplicate. Only
            // this form (one opened since is a new state object), and the saved series is shown
            // only if the user is still on the channel tab: a save must not navigate them away.
            const after = selectPluginState(store.getState());
            if (after.recurringForm === form) {
                if (after.rhsTab === 'channel') {
                    dispatch(showRecurring(channelId, true, saved.id));
                }
                dispatch(closeRecurringForm());
            }
            return saved;
        } catch (error) {
            if (error instanceof ApiError && error.code === 'revision_mismatch') {
                await refreshSeries(channelId);
            }
            throw error;
        }
    };
    const onShowRecurring = (todo: Todo) => {
        if (todo.channel_id !== channelId) {
            const assigned = plugin.assigned.todos.find((item) => item.id === todo.id);
            if (assigned) {
                window.WebappUtils?.browserHistory.push(`/${assigned.team_name || currentTeamName}/channels/${assigned.channel_name}`);
            }
        }
        dispatch(showRecurring(todo.channel_id, true, todo.series_id));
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

    const channelTodos = useMemo(() => activeView?.todos ?? [], [activeView?.todos]);
    const tree = useMemo(() => buildTodoTree(channelTodos), [channelTodos]);
    const parentTodo = channelTodos.find((todo) => todo.id === plugin.addForm.parent_id) ?? closedView?.todos.find((todo) => todo.id === plugin.addForm.parent_id);
    // "Add todo" on another post starts a new draft (the form keeps its own state, so it must
    // remount); changing only the parent keeps what was typed.
    const addFormKey =`${plugin.addForm.post_id}\n${plugin.addForm.prefillMessage}`;
    const sharedItemProps = {
        siteURL,
        locale,
        users,
        t,
        onSetStatus,
        onEdit,
        onAssign,
        onDelete,
        onCommentsChanged: (todo: Todo) => refreshAfterMutation(todo.channel_id),
        onNeedUsers,
        onShowRecurring,
    };
    const directMessageUser = directMessageUserId ? users[directMessageUserId] : undefined;
    const directMessageFallback = channel?.display_name?.trim() ?? '';
    const directMessageSubtitle = !currentUserId ? '' :
        (directMessageUser?.username ? `@${directMessageUser.username}` :
            (directMessageFallback && !directMessageFallback.includes('__') ? directMessageFallback : ''));
    const channelSubtitle = channel?.type === 'D' ? directMessageSubtitle : (channel?.display_name ?? '');
    // Dismissing an error is the retry: a view that never loaded is requested again. (The
    // assigned list's effect does that by itself once its error is cleared.)
    const dismissAndRetry = (target: 'assigned' | TodoViewStatus) => {
        if (target === 'assigned') {
            dispatch(dismissError('assigned'));
            return;
        }
        dispatch(dismissError(channelId, target));
        const view = list?.[target];
        if (!view?.loaded) {
            void loadChannel(dispatch, client, channelId, target, view?.limit ?? PAGE_SIZE);
        }
    };
    const renderError = (error: string, target: 'assigned' | TodoViewStatus) => error && (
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
                    seriesSummary={recurring?.series.find((series) => series.id === node.todo.series_id)?.summary}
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
                    onError={(message) => onItemError('active', message)}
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
    // The space keeps the tab's accessible name readable ("Completed 21", not "Completed21").
    const badge = (count: number) => count > 0 && <>{' '}<span className='shared-todo-tab-badge'>{count}</span></>;

    return (
        <aside className='shared-todo-sidebar'>
            <header className='shared-todo-header'>
                <div>
                    <h2>{t('title')}</h2>
                    {channelSubtitle && <span>{channelSubtitle}</span>}
                </div>
                {plugin.rhsTab === 'channel' && list?.can_write && (
                    <AddButton t={t} onAdd={() => dispatch(openAddForm())} onRecurring={() => dispatch(openRecurringForm())}/>
                )}
            </header>
            <div className='shared-todo-tabs' role='tablist'>
                <button type='button' role='tab' aria-selected={plugin.rhsTab === 'channel'} onClick={() => dispatch(setTab('channel'))}>{t('channel')}{badge(list?.open_count ?? 0)}</button>
                <button type='button' role='tab' aria-selected={plugin.rhsTab === 'assigned'} onClick={() => dispatch(setTab('assigned'))}>{t('assigned')}{badge(plugin.assigned.total)}</button>
                <button type='button' role='tab' aria-selected={plugin.rhsTab === 'completed'} onClick={() => dispatch(setTab('completed'))}>{t('tabCompleted')}{badge(list?.done_count ?? 0)}</button>
            </div>
            <div className='shared-todo-content'>
                {plugin.rhsTab === 'channel' && (
                    <>
                        {renderError(activeView?.error ?? '', 'active')}
                        {plugin.recurringForm.open && list?.can_write && (!plugin.recurringForm.seriesId || editingSeries) && (
                            <RecurringForm key={`${channelId}:${plugin.recurringForm.seriesId}`} channelId={channelId} siteURL={siteURL} currentUser={currentUser} locale={locale} users={users} series={editingSeries} t={t} onSubmit={onSaveSeries} onClose={() => dispatch(closeRecurringForm())}/>
                        )}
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
                        {activeView?.loading && !activeView.loaded && <div className='shared-todo-state'>{t('loading')}</div>}
                        {!activeView?.loading && activeView?.loaded && activeView.total === 0 && <div className='shared-todo-state'>{t('emptyChannel')}</div>}
                        {tree.map(renderTreeNode)}
                        {activeView?.loaded && tree.length < activeView.total && (
                            <button type='button' className='shared-todo-show-more' disabled={activeView.loading} onClick={() => void loadChannel(dispatch, client, channelId, 'active', activeView.limit + PAGE_SIZE)}>{t('showMore')}</button>
                        )}
                        <RecurringSection
                            count={list?.series_count ?? 0}
                            state={recurring}
                            canWrite={Boolean(list?.can_write && (!recurring?.loaded || recurring.can_write))}
                            siteURL={siteURL}
                            locale={locale}
                            users={users}
                            t={t}
                            onToggle={(shown) => dispatch(showRecurring(channelId, shown))}
                            onRetry={() => void loadRecurring(dispatch, client, channelId)}
                            onEdit={(series) => dispatch(openRecurringForm(series.id))}
                            onRun={(series) => writeSeries(series, async () => { dispatch(todoUpserted(await client.runSeries(series.channel_id, series.id), true)); })}
                            onPause={(series) => writeSeries(series, () => client.pauseSeries(series.channel_id, series.id, series.revision))}
                            onResume={(series) => writeSeries(series, () => client.resumeSeries(series.channel_id, series.id, series.revision))}
                            onDelete={(series) => writeSeries(series, () => client.deleteSeries(series.channel_id, series.id, series.revision))}
                        />
                    </>
                )}
                {plugin.rhsTab === 'assigned' && (
                    <>
                        {renderError(plugin.assigned.error, 'assigned')}
                        {plugin.assigned.loading && !plugin.assigned.loaded && <div className='shared-todo-state'>{t('loading')}</div>}
                        {!plugin.assigned.loading && plugin.assigned.loaded && plugin.assigned.total === 0 && <div className='shared-todo-state'>{t('emptyAssigned')}</div>}
                        {Object.values(assignedGroups).map((todos) => {
                            const first = todos[0];
                            if (!first) {
                                return null;
                            }
                            const teamName = first.team_name || currentTeamName;
                            return (
                                <section className='shared-todo-group' key={first.channel_id}>
                                    <button type='button' className='shared-todo-group__header' onClick={() => window.WebappUtils?.browserHistory.push(`/${teamName}/channels/${first.channel_name}`)}>{first.channel_display_name}</button>
                                    {todos.map((todo) => {
                                        const parent = plugin.assigned.todos.find((candidate) => candidate.id === todo.parent_id) ??
                                            plugin.channels[todo.channel_id]?.active.todos.find((candidate) => candidate.id === todo.parent_id);
                                        return (
                                            <TodoItem
                                                key={todo.id}
                                                todo={todo}
                                                seriesSummary={plugin.recurring[todo.channel_id]?.series.find((series) => series.id === todo.series_id)?.summary}
                                                assignedView={true}
                                                parentMessage={parent ? firstLine(parent.message) : todo.parent_message}
                                                canWrite={todo.can_write}
                                                onError={(message) => onItemError('assigned', message)}
                                                {...sharedItemProps}
                                            />
                                        );
                                    })}
                                </section>
                            );
                        })}
                        {plugin.assigned.loaded && plugin.assigned.todos.length < plugin.assigned.total && (
                            <button type='button' className='shared-todo-show-more' disabled={plugin.assigned.loading} onClick={() => void loadAssigned(dispatch, client, false, plugin.assigned.limit + PAGE_SIZE)}>{t('showMore')}</button>
                        )}
                    </>
                )}
                {plugin.rhsTab === 'completed' && (
                    <>
                        {renderError(closedView?.error ?? '', 'closed')}
                        {closedView?.loading && !closedView.loaded && <div className='shared-todo-state'>{t('loading')}</div>}
                        {!closedView?.loading && closedView?.loaded && closedView.total === 0 && <div className='shared-todo-state'>{t('emptyCompleted')}</div>}
                        {closedView?.todos.map((todo) => (
                            <TodoItem
                                key={todo.id}
                                todo={todo}
                                seriesSummary={recurring?.series.find((series) => series.id === todo.series_id)?.summary}
                                assignedView={true}
                                parentMessage={todo.parent_message}
                                canWrite={Boolean(list?.can_write)}
                                onError={(message) => onItemError('closed', message)}
                                {...sharedItemProps}
                            />
                        ))}
                        {closedView?.loaded && closedView.todos.length < closedView.total && (
                            <button type='button' className='shared-todo-show-more' disabled={closedView.loading} onClick={() => void loadChannel(dispatch, client, channelId, 'closed', closedView.limit + PAGE_SIZE)}>{t('showMore')}</button>
                        )}
                    </>
                )}
            </div>
        </aside>
    );
}

export default SidebarRight;
