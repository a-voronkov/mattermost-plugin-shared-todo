import {ApiClient} from './client';
import {loadRecurring, refreshRecurringIfShown} from './data';
import {pluginStateKey} from './manifest';
import {initialState, reducer} from './reducer';
import {recurringReceived, showRecurring, type PluginAction} from './actions';
import type {RootState, SeriesListResponse} from './types';
import {series} from '../test/recurring';

describe('recurring data', () => {
    afterEach(() => jest.restoreAllMocks());

    it('drops a stale list response after a newer request finishes', async () => {
        let resolve!: (response: SeriesListResponse) => void;
        jest.spyOn(ApiClient.prototype, 'listSeries').mockImplementationOnce(() => new Promise((done) => { resolve = done; }))
            .mockResolvedValueOnce({channel_id: 'channel-1', series: [{...series, revision: 4}], can_write: true});
        const dispatch = jest.fn();
        const client = new ApiClient('');
        const pending = loadRecurring(dispatch, client, 'channel-1');
        await loadRecurring(dispatch, client, 'channel-1');
        resolve({channel_id: 'channel-1', series: [series], can_write: true});
        await pending;
        const received = dispatch.mock.calls.map(([action]) => action as PluginAction).filter((action) => action.type === recurringReceived({channel_id: '', series: [], can_write: true}).type);
        expect(received).toHaveLength(1);
        expect(received[0]).toMatchObject({response: {series: [{revision: 4}]}});
    });

    it('records load errors and refreshes only shown sections', async () => {
        jest.spyOn(ApiClient.prototype, 'listSeries').mockRejectedValue(new Error('Load failed'));
        const dispatch = jest.fn();
        const client = new ApiClient('');
        const root = {entities: {channels: {currentChannelId: 'channel-1'}}, [pluginStateKey]: initialState} as unknown as RootState;
        await refreshRecurringIfShown(dispatch, client, root, 'channel-1');
        expect(dispatch).not.toHaveBeenCalled();
        const shown = reducer(initialState, showRecurring('channel-1'));
        await refreshRecurringIfShown(dispatch, client, {...root, [pluginStateKey]: shown}, 'channel-1');
        expect(dispatch).toHaveBeenLastCalledWith(expect.objectContaining({channelId: 'channel-1', error: 'Load failed'}));
    });
});
