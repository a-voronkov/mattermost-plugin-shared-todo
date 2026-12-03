import React, {useEffect, useMemo} from 'react';
import {useDispatch, useSelector} from 'react-redux';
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
    usersReceived,
    type PluginAction,
} from '../actions';
import {ApiClient} from '../client';
import {loadAssigned, loadChannel, loadUsers} from '../data';
import {getTranslator} from '../i18n';
import {selectCurrentChannelId, selectCurrentUser, selectPluginState, selectSiteURL} from '../selectors';
import type {AssignedTodo, CreateTodoInput, RootState, Todo, UserProfile} from '../types';
import {AddTodoForm} from './AddTodoForm';
import {TodoItem} from './TodoItem';

const errorText = (error: unknown) => error instanceof Error ? error.message : String(error);

export function SidebarRight(): React.ReactElement {
    const dispatch = useDispatch<Dispatch<PluginAction>>();
    const plugin = useSelector(selectPluginState);
    const channelId = useSelector(selectCurrentChannelId);
    const currentUser = useSelector(selectCurrentUser);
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

    useEffect(() => {
        void loadChannel(dispatch, client, channelId, plugin.showCompleted);
    }, [channelId, client, dispatch, plugin.showCompleted]);

    useEffect(() => {
        if (plugin.rhsTab === 'assigned' && !plugin.assigned.loaded && !plugin.assigned.loading) {
            void loadAssigned(dispatch, client, false);
        }
    }, [client, dispatch, plugin.assigned.loaded, plugin.assigned.loading, plugin.rhsTab]);

    const visibleTodos = plugin.rhsTab === 'channel' ? (list?.todos ?? []) : plugin.assigned.todos;
    const missingUserIds = useMemo(() => {
        const ids = visibleTodos.flatMap((todo) => [todo.creator_id, todo.assignee_id ?? '', todo.completed_by ?? '']);
        return [...new Set(ids.filter((id) => id && !users[id]))];
    }, [users, visibleTodos]);
    const missingKey = missingUserIds.join(',');
    useEffect(() => {
        if (missingKey) {
            void loadUsers(dispatch, client, missingKey.split(','));
        }
    }, [client, dispatch, missingKey]);

    const refreshAssignedIfLoaded = async () => {
        if (plugin.assigned.loaded) {
            await loadAssigned(dispatch, client, false);
        }
    };
    const onToggle = async (todo: Todo) => {
        const updated = todo.status === 'done' ? await client.reopenTodo(todo.channel_id, todo.id) : await client.completeTodo(todo.channel_id, todo.id);
        dispatch(todoUpserted(updated, plugin.showCompleted));
        await refreshAssignedIfLoaded();
    };
    const onEdit = async (todo: Todo, message: string, description: string) => {
        dispatch(todoUpserted(await client.editTodo(todo.channel_id, todo.id, {message, description}), plugin.showCompleted));
        await refreshAssignedIfLoaded();
    };
    const onAssign = async (todo: Todo, assigneeId: string) => {
        const updated = await client.assignTodo(todo.channel_id, todo.id, assigneeId);
        dispatch(todoUpserted(updated, plugin.showCompleted));
        if (updated.assignee_id && !users[updated.assignee_id]) {
            const fetched = await client.getUsersByIds([updated.assignee_id]);
            dispatch(usersReceived(fetched));
        }
        await refreshAssignedIfLoaded();
    };
    const onDelete = async (todo: Todo) => {
        await client.deleteTodo(todo.channel_id, todo.id);
        dispatch(todoDeleted(todo.channel_id, todo.id));
        await refreshAssignedIfLoaded();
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
            dispatch(todoUpserted(await client.createTodo(channelId, input), plugin.showCompleted));
            await refreshAssignedIfLoaded();
        } catch (error) {
            throw new Error(errorText(error));
        }
    };

    const sharedItemProps = {siteURL, locale, users, t, onToggle, onEdit, onAssign, onDelete};
    const renderError = (error: string, target: string) => error && (
        <div className='shared-todo-error' role='alert'>
            <span>{error}</span>
            <button type='button' onClick={() => dispatch(dismissError(target))}>{t('dismiss')}</button>
        </div>
    );

    const openTodos = list?.todos.filter((todo) => todo.status === 'open') ?? [];
    const doneTodos = list?.todos.filter((todo) => todo.status === 'done') ?? [];
    const assignedGroups = plugin.assigned.todos.reduce<Record<string, AssignedTodo[]>>((groups, todo) => {
        (groups[todo.channel_id] ??= []).push(todo);
        return groups;
    }, {});

    return (
        <aside className='shared-todo-sidebar'>
            <header className='shared-todo-header'>
                <div>
                    <h2>{t('title')}</h2>
                    <span>{channel?.display_name || channel?.name || ''}</span>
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
                                channelId={channelId}
                                siteURL={siteURL}
                                prefillMessage={plugin.addForm.prefillMessage}
                                postId={plugin.addForm.post_id}
                                users={users}
                                t={t}
                                onSubmit={onCreate}
                                onClose={() => dispatch(closeAddForm())}
                            />
                        )}
                        {list?.loading && !list.loaded && <div className='shared-todo-state'>{t('loading')}</div>}
                        {!list?.loading && list?.loaded && openTodos.length === 0 && <div className='shared-todo-state'>{t('emptyChannel')}</div>}
                        {openTodos.map((todo) => <TodoItem key={todo.id} todo={todo} canWrite={Boolean(list?.can_write)} onError={(message) => onItemError(channelId, message)} {...sharedItemProps}/>)}
                        {Boolean(list?.done_count) && (
                            <button
                                type='button'
                                className='shared-todo-completed-toggle'
                                onClick={() => dispatch(setShowCompleted(!plugin.showCompleted))}
                            >
                                {plugin.showCompleted ? t('hideCompleted', {count: list?.done_count ?? 0}) : t('showCompleted', {count: list?.done_count ?? 0})}
                            </button>
                        )}
                        {plugin.showCompleted && doneTodos.map((todo) => <TodoItem key={todo.id} todo={todo} canWrite={Boolean(list?.can_write)} onError={(message) => onItemError(channelId, message)} {...sharedItemProps}/>)}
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
                                    {todos.map((todo) => <TodoItem key={todo.id} todo={todo} canWrite={true} onError={(message) => onItemError('assigned', message)} {...sharedItemProps}/>)}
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
