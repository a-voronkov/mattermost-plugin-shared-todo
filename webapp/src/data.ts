import type {Dispatch} from 'redux';

import {assignedFailed, assignedReceived, assignedRequested, channelFailed, channelReceived, channelRequested, recurringFailed, recurringReceived, recurringRequested, usersReceived, type PluginAction} from './actions';
import {ApiClient} from './client';
import {selectPluginState} from './selectors';
import {PAGE_SIZE} from './types';
import type {RootState, TodoViewStatus} from './types';

const errorText = (error: unknown): string => error instanceof Error ? error.message : String(error);

const latestRecurringRequest = new Map<string, number>();
let recurringRequestSeq = 0;

export async function loadRecurring(dispatch: Dispatch<PluginAction>, client: ApiClient, channelId: string): Promise<void> {
    if (!channelId) {
        return;
    }
    const seq = ++recurringRequestSeq;
    latestRecurringRequest.set(channelId, seq);
    dispatch(recurringRequested(channelId));
    try {
        const response = await client.listSeries(channelId);
        if (latestRecurringRequest.get(channelId) === seq) {
            dispatch(recurringReceived(response));
        }
    } catch (error) {
        if (latestRecurringRequest.get(channelId) === seq) {
            dispatch(recurringFailed(channelId, errorText(error)));
        }
    }
}

export function refreshRecurringIfShown(dispatch: Dispatch<PluginAction>, client: ApiClient, root: RootState, channelId: string): Promise<void> {
    return root.entities.channels.currentChannelId === channelId && selectPluginState(root).recurring[channelId]?.shown ?
        loadRecurring(dispatch, client, channelId) : Promise.resolve();
}

// The newest request per channel: responses to older ones are dropped, so two quick changes
// whose refetches return out of order cannot leave the older state on screen.
const latestChannelRequest = new Map<string, number>();
let channelRequestSeq = 0;

export async function loadChannel(dispatch: Dispatch<PluginAction>, client: ApiClient, channelId: string, status: TodoViewStatus, limit = PAGE_SIZE): Promise<void> {
    if (!channelId) {
        return;
    }
    const key = `${channelId}:${status}`;
    const seq = ++channelRequestSeq;
    latestChannelRequest.set(key, seq);
    dispatch(channelRequested(channelId, status, limit));
    try {
        const response = await client.getTodoPage(channelId, status, limit);
        if (latestChannelRequest.get(key) === seq) {
            dispatch(channelReceived(status, limit, response));
        }
    } catch (error) {
        if (latestChannelRequest.get(key) === seq) {
            dispatch(channelFailed(channelId, status, errorText(error)));
        }
    }
}

// Same ordering for the "assigned to me" list: only the newest request's answer is applied.
let latestAssignedRequest = 0;

export async function loadAssigned(dispatch: Dispatch<PluginAction>, client: ApiClient, reminder: boolean, limit = PAGE_SIZE): Promise<void> {
    const seq = ++latestAssignedRequest;
    dispatch(assignedRequested(limit));
    try {
        const response = await client.getAssigned(reminder, limit);
        if (seq === latestAssignedRequest) {
            dispatch(assignedReceived(limit, response));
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

// The refresh helpers read the store when called, never a snapshot taken before an await.
export function refreshChannelIfShown(dispatch: Dispatch<PluginAction>, client: ApiClient, root: RootState, channelId: string): Promise<void> {
    const plugin = selectPluginState(root);
    const list = plugin.channels[channelId];
    const requests: Array<Promise<void>> = [];
    if (list && isShown(list.active)) {
        requests.push(loadChannel(dispatch, client, channelId, 'active', list.active.limit));
    }
    if (list && isShown(list.closed)) {
        requests.push(loadChannel(dispatch, client, channelId, 'closed', list.closed.limit));
    }
    return Promise.all(requests).then(() => undefined);
}

export function refreshAssignedIfShown(dispatch: Dispatch<PluginAction>, client: ApiClient, root: RootState): Promise<void> {
    const assigned = selectPluginState(root).assigned;
    return isShown(assigned) ? loadAssigned(dispatch, client, false, assigned.limit) : Promise.resolve();
}

// loadUsers reports whether the users were loaded, so a caller may ask for them again later.
export async function loadUsers(dispatch: Dispatch<PluginAction>, client: ApiClient, ids: string[]): Promise<boolean> {
    const unique = [...new Set(ids.filter(Boolean))];
    if (!unique.length) {
        return true;
    }
    try {
        dispatch(usersReceived(await client.getUsersByIds(unique)));
        return true;
    } catch {
        // A missing display name is non-fatal; the UI keeps its localized fallback.
        return false;
    }
}
