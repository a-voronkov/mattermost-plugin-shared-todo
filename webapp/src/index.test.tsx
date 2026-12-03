import {ApiClient} from './client';
import {channelReceived, showRecurring, type PluginAction} from './actions';
import {pluginId, pluginStateKey} from './manifest';
import {initialState, reducer} from './reducer';
import type {PluginStore, Registry, RootState} from './types';

describe('recurring WebSocket handler', () => {
    afterEach(() => jest.restoreAllMocks());

    it('refreshes counts when hidden, series when shown, and recovers on reconnect', async () => {
        window.registerPlugin = jest.fn();
        const {default: SharedTodoPlugin} = await import('./index');
        const response = {channel_id: 'c', revision: 1, todos: [], total: 0, open_count: 0, done_count: 0, series_count: 2, can_write: true};
        let plugin = reducer(initialState, channelReceived('active', 20, response));
        const root = () => ({
            entities: {channels: {currentChannelId: 'c', channels: {}}, users: {currentUserId: 'u', profiles: {}}, teams: {currentTeamId: '', teams: {}}, general: {config: {}}, posts: {posts: {}}},
            [pluginStateKey]: plugin,
        }) as RootState;
        const handlers: Record<string, (event: {data?: Record<string, unknown>}) => void> = {};
        let reconnect: (() => void) | undefined;
        const registry: Registry = {
            registerReducer: jest.fn(), registerRightHandSidebarComponent: jest.fn(() => ({showRHSPlugin: {}, toggleRHSPlugin: {}})),
            registerWebSocketEventHandler: (event, handler) => { handlers[event] = handler; },
            registerReconnectHandler: (handler) => { reconnect = handler; },
        };
        const store: PluginStore = {getState: root, dispatch: (action) => { plugin = reducer(plugin, action as PluginAction); return action; }};
        const pages = jest.spyOn(ApiClient.prototype, 'getTodoPage').mockResolvedValue(response);
        const lists = jest.spyOn(ApiClient.prototype, 'listSeries').mockResolvedValue({channel_id: 'c', series: [], can_write: true});
        jest.spyOn(ApiClient.prototype, 'getAssigned').mockResolvedValue({todos: [], total: 0});
        new SharedTodoPlugin().initialize(registry, store);
        const event = handlers[`custom_${pluginId}_recurring_changed`];
        expect(event).toBeDefined();
        event?.({data: {channel_id: 'c', channel_revision: 2, series_ids: 's', deleted_ids: ''}});
        await Promise.resolve();
        expect(pages).toHaveBeenCalledTimes(1);
        expect(lists).not.toHaveBeenCalled();
        plugin = reducer(plugin, showRecurring('c'));
        event?.({data: {channel_id: 'c'}});
        await Promise.resolve();
        expect(lists).toHaveBeenCalledTimes(1);
        reconnect?.();
        await Promise.resolve();
        expect(lists).toHaveBeenCalledTimes(2);
        event?.({data: {channel_id: 42}});
        expect(lists).toHaveBeenCalledTimes(2);
        plugin = reducer(plugin, showRecurring('another-channel'));
        event?.({data: {channel_id: 'another-channel'}});
        expect(lists).toHaveBeenCalledTimes(2);
    });
});
