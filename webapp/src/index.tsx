import React from 'react';
import type {Dispatch} from 'redux';

import {openAddForm, type PluginAction} from './actions';
import {ApiClient} from './client';
import {SidebarRight} from './components/SidebarRight';
import {loadAssigned, loadChannel} from './data';
import {getTranslator} from './i18n';
import {pluginId} from './manifest';
import reducer from './reducer';
import {selectPluginState, siteURLPath} from './selectors';
import type {PluginStore, Registry, RootState} from './types';

import './styles.scss';

function HeaderIcon(): React.ReactElement {
    return (
        <svg width='18' height='18' viewBox='0 0 18 18' fill='none' aria-hidden='true'>
            <rect x='2.5' y='2.5' width='13' height='13' rx='2' stroke='currentColor' strokeWidth='1.5'/>
            <path d='M5.5 9L8 11.5L12.75 6.75' stroke='currentColor' strokeWidth='1.5' strokeLinecap='round' strokeLinejoin='round'/>
        </svg>
    );
}

export default class SharedTodoPlugin {
    initialize(registry: Registry, store: PluginStore): void {
        registry.registerReducer(reducer);
        const state = store.getState();
        const currentUserId = state.entities.users.currentUserId;
        const t = getTranslator(state.entities.users.profiles[currentUserId]?.locale);
        const {showRHSPlugin, toggleRHSPlugin} = registry.registerRightHandSidebarComponent(SidebarRight, t('title'));

        if (registry.registerChannelHeaderButtonAction) {
            registry.registerChannelHeaderButtonAction(
                <HeaderIcon/>,
                () => store.dispatch(toggleRHSPlugin),
                t('title'),
                t('openTodos'),
            );
        }

        if (registry.registerAppBarComponent) {
            const path = siteURLPath(state.entities.general.config.SiteURL ?? '');
            registry.registerAppBarComponent(
                `${path}/plugins/${pluginId}/public/app-bar-icon.png`,
                () => store.dispatch(toggleRHSPlugin),
                t('openTodos'),
            );
        }

        if (registry.registerPostDropdownMenuAction) {
            registry.registerPostDropdownMenuAction(t('addTodo'), (postId) => {
                const post = store.getState().entities.posts.posts[postId];
                store.dispatch(openAddForm(post?.message ?? '', postId));
                store.dispatch(showRHSPlugin);
            });
        }

        const dispatch = store.dispatch as unknown as Dispatch<PluginAction>;
        const clientFor = (root: RootState) => new ApiClient(root.entities.general.config.SiteURL ?? '');
        const refreshChannel = (channelId: string) => {
            const root = store.getState();
            const plugin = selectPluginState(root);
            if (channelId === root.entities.channels.currentChannelId && plugin.channels[channelId]?.loaded) {
                void loadChannel(dispatch, clientFor(root), channelId, plugin.showCompleted);
            }
        };
        const refreshAssigned = () => {
            const root = store.getState();
            if (selectPluginState(root).assigned.loaded) {
                void loadAssigned(dispatch, clientFor(root), false);
            }
        };

        registry.registerWebSocketEventHandler?.(`custom_${pluginId}_todos_changed`, (event) => {
            const channelId = event.data?.channel_id;
            if (typeof channelId === 'string') {
                refreshChannel(channelId);
            }
        });
        registry.registerWebSocketEventHandler?.(`custom_${pluginId}_assigned_changed`, refreshAssigned);
        registry.registerReconnectHandler?.(() => {
            const root = store.getState();
            const plugin = selectPluginState(root);
            const channelId = root.entities.channels.currentChannelId;
            if (plugin.rhsTab === 'channel' && plugin.channels[channelId]?.loaded) {
                void loadChannel(dispatch, clientFor(root), channelId, plugin.showCompleted);
            }
            if (plugin.rhsTab === 'assigned' && plugin.assigned.loaded) {
                void loadAssigned(dispatch, clientFor(root), false);
            }
        });

        void loadAssigned(dispatch, clientFor(state), true);
    }
}

window.registerPlugin(pluginId, new SharedTodoPlugin());
