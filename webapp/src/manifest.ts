import manifest from '../../plugin.json';

export const pluginId = typeof __PLUGIN_ID__ === 'undefined' ? manifest.id : __PLUGIN_ID__;
export const pluginVersion = typeof __PLUGIN_VERSION__ === 'undefined' ? manifest.version : __PLUGIN_VERSION__;
export const pluginStateKey = `plugins-${pluginId}`;
