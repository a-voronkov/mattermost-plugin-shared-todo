import React from 'react';
import {act, fireEvent, render, screen, waitFor} from '@testing-library/react';
import {Provider} from 'react-redux';
import {createStore} from 'redux';

import {openAddForm, openRecurringForm, setTab, showRecurring} from './actions';
import {SidebarRight} from './components/SidebarRight';
import {pluginStateKey} from './manifest';
import {initialState, reducer} from './reducer';
import type {PluginState, RootState, Todo} from './types';

const todo: Todo = {
    id: 'task1', channel_id: 'channel1', message: 'Existing channel task', creator_id: 'user1',
    status: 'open', revision: 1, create_at: 1, update_at: 1, can_delete: true,
    subtask_count: 0, subtask_done_count: 0,
};

// The released v0.2 cache, retained by the host when it replaces a plugin reducer.
const legacy = {
    channels: {channel1: {channel_id: 'channel1', revision: 1, todos: [todo], open_count: 1, done_count: 0, can_write: true, loading: false, error: '', loaded: true}},
    assigned: {todos: [], loading: true, error: 'An old request failed', loaded: true},
    rhsTab: 'channel', addForm: {open: false, prefillMessage: '', post_id: '', parent_id: ''}, showCompleted: false,
    users: {user1: {id: 'user1', username: 'alex', first_name: '', last_name: '', nickname: '', locale: 'en'}},
} as unknown as PluginState;

function upgradeStore(retained: PluginState = legacy) {
    const host = {
        entities: {
            channels: {currentChannelId: 'channel1', channels: {channel1: {id: 'channel1', display_name: 'Town Square', name: 'town-square', type: 'O', team_id: 'team1'}}},
            users: {currentUserId: 'user1', profiles: {user1: {id: 'user1', username: 'alex', locale: 'en'}}},
            teams: {currentTeamId: 'team1', teams: {team1: {id: 'team1', name: 'core'}}},
            general: {config: {SiteURL: ''}}, posts: {posts: {}},
        },
        [pluginStateKey]: retained,
    } as unknown as RootState;
    return createStore((state: RootState = host, action: {type: string}) => ({
        ...state,
        [pluginStateKey]: reducer(state[pluginStateKey] as PluginState, action as never),
    }));
}

beforeEach(() => {
    // Only HTTP is replaced. The real component, Redux reducer and data loading run.
    globalThis.fetch = jest.fn(async (input: RequestInfo | URL) => {
        const path = String(input);
        const response = path.includes('/assigned') ? {
            todos: [{...todo, id: 'assigned1', message: 'Fresh assignment', channel_display_name: 'Town Square', channel_name: 'town-square', channel_type: 'O', team_name: 'core', can_write: true}], total: 1,
        } : {
            channel_id: 'channel1', revision: 2, todos: path.includes('status=closed') ? [{...todo, id: 'done1', message: 'Fresh completed task', status: 'done'}] : [todo], open_count: 1, done_count: 1, can_write: true, total: 1,
        };
        return {ok: true, status: 200, text: async () => JSON.stringify(response)} as Response;
    });
});

it('renders and reloads an existing channel after a live v0.2 upgrade', async () => {
    const store = upgradeStore();
    render(<Provider store={store}><SidebarRight/></Provider>);
    await waitFor(() => expect(screen.getByText('Existing channel task')).not.toBeNull());
});

it('reloads assignments instead of retaining an obsolete loaded or loading cache', async () => {
    const store = upgradeStore();
    store.dispatch(setTab('assigned'));
    render(<Provider store={store}><SidebarRight/></Provider>);
    await waitFor(() => expect(screen.getByText('Fresh assignment')).not.toBeNull());
    expect((store.getState()[pluginStateKey] as PluginState).assigned.total).toBe(1);
});

it('loads the new completed view after upgrading an existing channel', async () => {
    const store = upgradeStore();
    render(<Provider store={store}><SidebarRight/></Provider>);
    await waitFor(() => expect(screen.getByText('Existing channel task')).not.toBeNull());
    fireEvent.click(screen.getByRole('tab', {name: /Completed/}));
    await waitFor(() => expect(screen.getByText('Fresh completed task')).not.toBeNull());
});

it('preserves the source-linked add form and profiles without mutating the old state', () => {
    const draft = {...legacy, rhsTab: 'assigned' as const, addForm: {open: true, prefillMessage: 'Draft from the source post', post_id: 'post1', parent_id: 'parent1'}};
    const before = JSON.stringify(draft);
    const state = reducer(draft, {type: 'host/replaced-reducer'} as never);
    expect(state.addForm).toEqual({open: true, prefillMessage: 'Draft from the source post', post_id: 'post1', parent_id: 'parent1'});
    expect(state.users.user1?.username).toBe('alex');
    expect(state.rhsTab).toBe('assigned');
    expect(JSON.stringify(draft)).toBe(before);
    expect(state.assigned).toMatchObject({loaded: false, loading: false, error: ''});
});

it('does not discard a current-format draft on unrelated host actions', () => {
    const draft = reducer(initialState, openAddForm('New draft', 'post2'));
    expect(reducer(draft, {type: 'host/unrelated-event'} as never)).toBe(draft);
});

// The schema 1 state (paginated lists, no recurring series), retained across a live upgrade.
const schema1 = {
    schemaVersion: 1,
    channels: {channel1: {channel_id: 'channel1', revision: 1, open_count: 1, done_count: 0, can_write: true, active: {todos: [todo], total: 1, limit: 20, loading: false, error: '', loaded: true}, closed: {todos: [], total: 0, limit: 20, loading: false, error: '', loaded: false}}},
    assigned: {todos: [], total: 0, limit: 20, loading: false, error: '', loaded: true},
    rhsTab: 'assigned', addForm: {open: true, prefillMessage: 'Draft', post_id: 'post1', parent_id: ''},
    users: {user1: {id: 'user1', username: 'alex', first_name: '', last_name: '', nickname: '', locale: 'en'}},
} as unknown as PluginState;

it('adds the recurring slices to a schema 1 state and drops its caches', () => {
    const state = reducer(schema1, {type: 'host/replaced-reducer'} as never);
    expect(state.schemaVersion).toBe(initialState.schemaVersion);
    expect(state.recurring).toEqual({});
    expect(state.recurringForm).toEqual({open: false, seriesId: ''});
    expect(state.channels).toEqual({});
    expect(state.assigned.loaded).toBe(false);
    expect(state.addForm).toEqual({open: true, prefillMessage: 'Draft', post_id: 'post1', parent_id: ''});
    expect(state.rhsTab).toBe('assigned');
    expect(state.users.user1?.username).toBe('alex');
    expect(reducer(schema1, openRecurringForm('series1')).recurringForm).toEqual({open: true, seriesId: 'series1'});
    expect(reducer(schema1, showRecurring('channel1')).recurring.channel1?.shown).toBe(true);
});

it('ignores a late schema 1 action, whose response carries no series count', () => {
    const fresh = reducer(schema1, {type: 'host/replaced-reducer'} as never);
    const late = {type: 'shared-todo/v1/channel-received', status: 'active', limit: 20, response: {channel_id: 'channel1', revision: 9, todos: [todo], open_count: 1, done_count: 0, can_write: true, total: 1}};
    expect(reducer(fresh, late as never)).toBe(fresh);
});

it('renders the channel and its add menu after a live upgrade from schema 1', async () => {
    const store = upgradeStore(schema1);
    render(<Provider store={store}><SidebarRight/></Provider>);
    act(() => { store.dispatch(setTab('channel')); });
    await waitFor(() => expect(screen.getByText('Existing channel task')).not.toBeNull());
    fireEvent.click(screen.getByRole('button', {name: 'More add options'}));
    expect(screen.getByRole('menuitem', {name: 'Add recurring todo…'})).not.toBeNull();
});

// Wire-format actions from the released v0.2 data loaders. Keep these literal: an
// outstanding old bundle's closure does not start using the new action creators.
it.each(['channel', 'assigned'] as const)('keeps fresh %s pages when a pending v0.2 request completes after upgrade', async (target) => {
    let finishLegacy!: () => void;
    const pending = new Promise<void>((resolve) => { finishLegacy = resolve; });
    const store = upgradeStore();
    const legacyResponse = target === 'assigned' ? {todos: [{...todo, message: 'Stale assignment'}]} : {
        channel_id: 'channel1', revision: 1, todos: [{...todo, message: 'Stale channel task'}], open_count: 1, done_count: 0, can_write: true,
    };
    const legacyCompletion = pending.then(() => store.dispatch({type: `shared-todo/${target}-received`, response: legacyResponse} as never));
    if (target === 'assigned') {
        store.dispatch(setTab('assigned'));
    }
    render(<Provider store={store}><SidebarRight/></Provider>);
    const freshMessage = target === 'assigned' ? 'Fresh assignment' : 'Existing channel task';
    await waitFor(() => expect(screen.getByText(freshMessage)).not.toBeNull());
    const fresh = store.getState()[pluginStateKey];
    await act(async () => {
        finishLegacy();
        await legacyCompletion;
    });
    expect(store.getState()[pluginStateKey]).toBe(fresh);
    expect(screen.getByText(freshMessage)).not.toBeNull();
});

it.each(['channel', 'assigned'] as const)('ignores late v0.2 %s request/error actions after loading current pages', async (target) => {
    const store = upgradeStore();
    if (target === 'assigned') {
        store.dispatch(setTab('assigned'));
    }
    render(<Provider store={store}><SidebarRight/></Provider>);
    await waitFor(() => expect(screen.getByText(target === 'assigned' ? 'Fresh assignment' : 'Existing channel task')).not.toBeNull());
    const fresh = store.getState()[pluginStateKey];
    act(() => {
        store.dispatch({type: `shared-todo/${target}-requested`, channelId: 'channel1'} as never);
        store.dispatch({type: `shared-todo/${target}-failed`, channelId: 'channel1', error: 'Late legacy failure'} as never);
    });
    expect(store.getState()[pluginStateKey]).toBe(fresh);
    expect(screen.queryByText('Late legacy failure')).toBeNull();
});
