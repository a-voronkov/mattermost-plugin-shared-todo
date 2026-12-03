import type {Dispatch} from 'redux';

import {assignedFailed, assignedReceived, assignedRequested, channelFailed, channelReceived, channelRequested, usersReceived, type PluginAction} from './actions';
import {ApiClient} from './client';

const errorText = (error: unknown): string => error instanceof Error ? error.message : String(error);

export async function loadChannel(dispatch: Dispatch<PluginAction>, client: ApiClient, channelId: string, includeDone: boolean): Promise<void> {
    if (!channelId) {
        return;
    }
    dispatch(channelRequested(channelId));
    try {
        dispatch(channelReceived(await client.getTodos(channelId, includeDone)));
    } catch (error) {
        dispatch(channelFailed(channelId, errorText(error)));
    }
}

export async function loadAssigned(dispatch: Dispatch<PluginAction>, client: ApiClient, reminder: boolean): Promise<void> {
    dispatch(assignedRequested());
    try {
        dispatch(assignedReceived(await client.getAssigned(reminder)));
    } catch (error) {
        dispatch(assignedFailed(errorText(error)));
    }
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
