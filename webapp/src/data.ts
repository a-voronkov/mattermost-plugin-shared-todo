import type {Dispatch} from 'redux';

import {assignedFailed, assignedReceived, assignedRequested, channelFailed, channelReceived, channelRequested, usersReceived, type PluginAction} from './actions';
import {ApiClient} from './client';
import {selectPluginState} from './selectors';
import type {RootState} from './types';

const errorText = (error: unknown): string => error instanceof Error ? error.message : String(error);

// The newest request per channel: responses to older ones are dropped, so two quick changes
// whose refetches return out of order cannot leave the older state on screen.
const latestChannelRequest = new Map<string, number>();
let channelRequestSeq = 0;

export async function loadChannel(dispatch: Dispatch<PluginAction>, client: ApiClient, channelId: string, includeDone: boolean): Promise<void> {
    if (!channelId) {
        return;
    }
    const seq = ++channelRequestSeq;
    latestChannelRequest.set(channelId, seq);
    dispatch(channelRequested(channelId));
    try {
        const response = await client.getTodos(channelId, includeDone);
        if (latestChannelRequest.get(channelId) === seq) {
            dispatch(channelReceived(response));
        }
    } catch (error) {
        if (latestChannelRequest.get(channelId) === seq) {
            dispatch(channelFailed(channelId, errorText(error)));
        }
    }
}

// Same ordering for the "assigned to me" list: only the newest request's answer is applied.
let latestAssignedRequest = 0;

export async function loadAssigned(dispatch: Dispatch<PluginAction>, client: ApiClient, reminder: boolean): Promise<void> {
    const seq = ++latestAssignedRequest;
    dispatch(assignedRequested());
    try {
        const response = await client.getAssigned(reminder);
        if (seq === latestAssignedRequest) {
            dispatch(assignedReceived(response));
        }
    } catch (error) {
        if (seq === latestAssignedRequest) {
            dispatch(assignedFailed(errorText(error)));
        }
    }
}

// A view counts as shown once its first request has started, not only once it has loaded:
// a change announced while that request is in flight may not be in its answer, and the newer
// request supersedes it.
const isShown = (view: {loaded: boolean; loading: boolean} | undefined): boolean => Boolean(view && (view.loaded || view.loading));

// The refresh helpers read the store when called, never a snapshot taken before an await, so
// a preference changed meanwhile (e.g. Show completed) is the one used.
export function refreshChannelIfShown(dispatch: Dispatch<PluginAction>, client: ApiClient, root: RootState, channelId: string): Promise<void> {
    const plugin = selectPluginState(root);
    return isShown(plugin.channels[channelId]) ? loadChannel(dispatch, client, channelId, plugin.showCompleted) : Promise.resolve();
}

export function refreshAssignedIfShown(dispatch: Dispatch<PluginAction>, client: ApiClient, root: RootState): Promise<void> {
    return isShown(selectPluginState(root).assigned) ? loadAssigned(dispatch, client, false) : Promise.resolve();
}

export async function loadUsers(dispatch: Dispatch<PluginAction>, client: ApiClient, ids: string[]): Promise<void> {
    const unique = [...new Set(ids.filter(Boolean))];
    if (!unique.length) {
        return;
    }
    try {
        dispatch(usersReceived(await client.getUsersByIds(unique)));
    } catch {
        // A missing display name is non-fatal; the UI keeps its localized fallback.
    }
}
