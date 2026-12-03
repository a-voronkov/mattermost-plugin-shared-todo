import {initialState} from './reducer';
import {pluginStateKey} from './manifest';
import type {PluginState, RootState, UserProfile} from './types';

export const selectPluginState = (state: RootState): PluginState => (state[pluginStateKey] as PluginState | undefined) ?? initialState;
export const selectSiteURL = (state: RootState): string => state.entities.general.config.SiteURL ?? '';
export const selectCurrentChannelId = (state: RootState): string => state.entities.channels.currentChannelId;
export const selectCurrentUser = (state: RootState): UserProfile | undefined => state.entities.users.profiles[state.entities.users.currentUserId];

export function siteURLPath(siteURL: string): string {
    if (!siteURL) {
        return '';
    }
    try {
        const path = new URL(siteURL, window.location.origin).pathname;
        return path === '/' ? '' : path.replace(/\/$/, '');
    } catch {
        return siteURL.replace(/\/$/, '');
    }
}

export function displayName(user: UserProfile | undefined, fallback: string): string {
    if (!user) {
        return fallback;
    }
    return user.nickname || [user.first_name, user.last_name].filter(Boolean).join(' ') || `@${user.username}`;
}
