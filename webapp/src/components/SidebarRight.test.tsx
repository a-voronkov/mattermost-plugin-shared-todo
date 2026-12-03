import React from 'react';
import {fireEvent, render, screen, waitFor} from '@testing-library/react';
import {Provider} from 'react-redux';
import {createStore} from 'redux';

import {pluginStateKey} from '../manifest';
import {initialState, reducer} from '../reducer';
import type {Channel, RootState, UserProfile} from '../types';
import {SidebarRight} from './SidebarRight';

const currentUser: UserProfile = {id: 'user-1', username: 'alex', first_name: 'Alex', last_name: '', nickname: '', locale: 'en'};

function makeStore(channel: Channel, profiles: Record<string, UserProfile> = {'user-1': currentUser}, currentUserId = 'user-1') {
    const host = {
        entities: {
            channels: {currentChannelId: channel.id, channels: {[channel.id]: channel}},
            users: {currentUserId, profiles},
            teams: {currentTeamId: 'team-1', teams: {'team-1': {id: 'team-1', name: 'core'}}},
            general: {config: {SiteURL: ''}},
            posts: {posts: {}},
        },
    } as RootState;
    const initial = {...host, [pluginStateKey]: initialState} as RootState;
    return createStore((state: RootState = initial, action: {type: string}): RootState => ({
        ...state,
        [pluginStateKey]: reducer(state[pluginStateKey] as typeof initialState, action as never),
    }));
}

function emptyList(channelId: string) {
    return {ok: true, status: 200, text: async () => JSON.stringify({channel_id: channelId, revision: 1, todos: [], open_count: 0, done_count: 0, can_write: true})};
}

describe('SidebarRight', () => {
    it('loads and renders the current channel tab', async () => {
        globalThis.fetch = jest.fn().mockResolvedValue({
            ok: true,
            status: 200,
            text: async () => JSON.stringify({
                channel_id: 'channel-1',
                revision: 1,
                todos: [{
                    id: 'todo-1', channel_id: 'channel-1', message: 'Channel task', creator_id: 'user-1',
                    status: 'open', revision: 1, create_at: 1, update_at: 1, can_delete: false,
                }],
                open_count: 1,
                done_count: 0,
                can_write: true,
            }),
        }) as unknown as typeof fetch;
        const store = makeStore({id: 'channel-1', display_name: 'Town Square', name: 'town-square', type: 'O', team_id: 'team-1'});

        render(<Provider store={store}><SidebarRight/></Provider>);

        expect(screen.getByText('Town Square')).not.toBeNull();
        await waitFor(() => expect(screen.getByText('Channel task')).not.toBeNull());
        expect(screen.getByRole('button', {name: 'Add todo'})).not.toBeNull();
    });

    it('shows a direct message peer username instead of the raw channel name', () => {
        globalThis.fetch = jest.fn().mockResolvedValue(emptyList('dm-1')) as unknown as typeof fetch;
        const peer: UserProfile = {id: 'user-2', username: 'maria', first_name: 'Maria', last_name: '', nickname: ''};
        const store = makeStore(
            {id: 'dm-1', display_name: 'Alex, Maria', name: 'user-1__user-2', type: 'D', team_id: ''},
            {'user-1': currentUser, 'user-2': peer},
        );

        render(<Provider store={store}><SidebarRight/></Provider>);

        expect(screen.getByText('@maria')).not.toBeNull();
        expect(screen.queryByText('user-1__user-2')).toBeNull();
    });

    it('loads a missing direct message peer before showing the subtitle', async () => {
        const peer: UserProfile = {id: 'user-2', username: 'maria', first_name: 'Maria', last_name: '', nickname: ''};
        globalThis.fetch = jest.fn().mockImplementation((url: string) => {
            if (url.endsWith('/api/v4/users/ids')) {
                return Promise.resolve({ok: true, status: 200, text: async () => JSON.stringify([peer])});
            }
            return Promise.resolve(emptyList('dm-1'));
        }) as unknown as typeof fetch;
        const store = makeStore({id: 'dm-1', display_name: '', name: 'user-1__user-2', type: 'D', team_id: ''});

        render(<Provider store={store}><SidebarRight/></Provider>);

        expect(screen.queryByText('user-1__user-2')).toBeNull();
        await waitFor(() => expect(screen.getByText('@maria')).not.toBeNull());
    });

    it('falls back to a safe direct message display name when the peer profile is unavailable', () => {
        globalThis.fetch = jest.fn().mockImplementation((url: string) => {
            if (url.endsWith('/api/v4/users/ids')) {
                return Promise.resolve({ok: true, status: 200, text: async () => JSON.stringify([])});
            }
            return Promise.resolve(emptyList('dm-1'));
        }) as unknown as typeof fetch;
        const store = makeStore({id: 'dm-1', display_name: 'Alex, Maria', name: 'user-1__user-2', type: 'D', team_id: ''});

        render(<Provider store={store}><SidebarRight/></Provider>);

        expect(screen.getByText('Alex, Maria')).not.toBeNull();
        expect(screen.queryByText('user-1__user-2')).toBeNull();
    });

    it('does not use a raw direct message name as the display name fallback', () => {
        globalThis.fetch = jest.fn().mockImplementation((url: string) => {
            if (url.endsWith('/api/v4/users/ids')) {
                return Promise.resolve({ok: true, status: 200, text: async () => JSON.stringify([])});
            }
            return Promise.resolve(emptyList('dm-1'));
        }) as unknown as typeof fetch;
        const store = makeStore({id: 'dm-1', display_name: 'user-1__user-2', name: 'user-1__user-2', type: 'D', team_id: ''});

        render(<Provider store={store}><SidebarRight/></Provider>);

        expect(screen.queryByText('user-1__user-2')).toBeNull();
    });

    it('shows no direct message peer until the current user is known', () => {
        globalThis.fetch = jest.fn().mockResolvedValue(emptyList('dm-1')) as unknown as typeof fetch;
        const peer: UserProfile = {id: 'user-2', username: 'maria', first_name: 'Maria', last_name: '', nickname: ''};
        const store = makeStore(
            {id: 'dm-1', display_name: 'Alex, Maria', name: 'user-1__user-2', type: 'D', team_id: ''},
            {'user-1': currentUser, 'user-2': peer},
            '',
        );

        render(<Provider store={store}><SidebarRight/></Provider>);

        expect(screen.queryByText('@alex')).toBeNull();
        expect(screen.queryByText('@maria')).toBeNull();
        expect(screen.queryByText('Alex, Maria')).toBeNull();
    });

    it('uses the current user for a direct message with yourself', () => {
        globalThis.fetch = jest.fn().mockResolvedValue(emptyList('dm-self')) as unknown as typeof fetch;
        const store = makeStore({id: 'dm-self', display_name: 'Alex', name: 'user-1__user-1', type: 'D', team_id: ''});

        render(<Provider store={store}><SidebarRight/></Provider>);

        expect(screen.getByText('@alex')).not.toBeNull();
    });

    it('shows a group message display name', () => {
        globalThis.fetch = jest.fn().mockResolvedValue(emptyList('group-1')) as unknown as typeof fetch;
        const store = makeStore({id: 'group-1', display_name: 'Launch crew', name: 'raw-group-name', type: 'G', team_id: ''});

        render(<Provider store={store}><SidebarRight/></Provider>);

        expect(screen.getByText('Launch crew')).not.toBeNull();
        expect(screen.queryByText('raw-group-name')).toBeNull();
    });

    it('renders no channel subtitle when a regular channel has no display name', () => {
        globalThis.fetch = jest.fn().mockResolvedValue(emptyList('channel-1')) as unknown as typeof fetch;
        const store = makeStore({id: 'channel-1', display_name: '', name: 'private-raw-name', type: 'P', team_id: 'team-1'});

        render(<Provider store={store}><SidebarRight/></Provider>);

        expect(screen.queryByText('private-raw-name')).toBeNull();
    });

    it('refreshes the channel after an edit revision conflict', async () => {
        const original = {
            id: 'todo-1', channel_id: 'channel-1', message: 'Original version', description: 'Old notes', creator_id: 'user-1',
            status: 'open', revision: 3, create_at: 1, update_at: 1, can_delete: false, subtask_count: 0, subtask_done_count: 0,
        };
        const current = {...original, message: 'Current server version', revision: 4};
        let listRequests = 0;
        const fetchMock = jest.fn().mockImplementation((_url: string, options?: RequestInit) => {
            if (options?.method === 'PATCH') {
                return Promise.resolve({
                    ok: false,
                    status: 409,
                    text: async () => JSON.stringify({error: 'Revision mismatch', code: 'revision_mismatch', todo: current}),
                });
            }
            listRequests++;
            const todo = listRequests === 1 ? original : current;
            return Promise.resolve({
                ok: true,
                status: 200,
                text: async () => JSON.stringify({channel_id: 'channel-1', revision: listRequests, todos: [todo], open_count: 1, done_count: 0, can_write: true}),
            });
        });
        globalThis.fetch = fetchMock as unknown as typeof fetch;
        const store = makeStore({id: 'channel-1', display_name: 'Town Square', name: 'town-square', type: 'O', team_id: 'team-1'});

        render(<Provider store={store}><SidebarRight/></Provider>);
        await waitFor(() => expect(screen.getByText('Original version')).not.toBeNull());
        fireEvent.click(screen.getByRole('button', {name: 'Todo actions'}));
        fireEvent.click(screen.getByRole('menuitem', {name: 'Edit'}));
        fireEvent.change(screen.getByRole('textbox', {name: 'Description'}), {target: {value: 'My stale edit'}});
        fireEvent.click(screen.getByRole('button', {name: 'Save'}));

        await waitFor(() => expect(screen.getByText('Current server version')).not.toBeNull());
        await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('This todo was changed meanwhile; showing the current version'));
        expect(listRequests).toBe(2);
    });
});
