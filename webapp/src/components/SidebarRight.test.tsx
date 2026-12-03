import React from 'react';
import {render, screen, waitFor} from '@testing-library/react';
import {Provider} from 'react-redux';
import {createStore} from 'redux';

import {pluginStateKey} from '../manifest';
import {initialState, reducer} from '../reducer';
import type {RootState} from '../types';
import {SidebarRight} from './SidebarRight';

describe('SidebarRight', () => {
    it('loads and renders the current channel tab', async () => {
        globalThis.fetch = jest.fn().mockResolvedValue({
            ok: true,
            status: 200,
            text: async () => JSON.stringify({
                channel_id: 'channel-1',
                todos: [{
                    id: 'todo-1', channel_id: 'channel-1', message: 'Channel task', creator_id: 'user-1',
                    status: 'open', create_at: 1, update_at: 1, can_delete: false,
                }],
                open_count: 1,
                done_count: 0,
                can_write: true,
            }),
        }) as unknown as typeof fetch;
        const host = {
            entities: {
                channels: {currentChannelId: 'channel-1', channels: {'channel-1': {id: 'channel-1', display_name: 'Town Square', name: 'town-square', type: 'O', team_id: 'team-1'}}},
                users: {currentUserId: 'user-1', profiles: {'user-1': {id: 'user-1', username: 'alex', first_name: 'Alex', last_name: '', nickname: '', locale: 'en'}}},
                teams: {currentTeamId: 'team-1', teams: {'team-1': {id: 'team-1', name: 'core'}}},
                general: {config: {SiteURL: ''}},
                posts: {posts: {}},
            },
        } as RootState;
        const initial = {...host, [pluginStateKey]: initialState} as RootState;
        const store = createStore((state: RootState = initial, action: {type: string}): RootState => ({
            ...state,
            [pluginStateKey]: reducer(state[pluginStateKey] as typeof initialState, action as never),
        }));

        render(<Provider store={store}><SidebarRight/></Provider>);

        expect(screen.getByText('Town Square')).not.toBeNull();
        await waitFor(() => expect(screen.getByText('Channel task')).not.toBeNull());
        expect(screen.getByRole('button', {name: 'Add todo'})).not.toBeNull();
    });
});
