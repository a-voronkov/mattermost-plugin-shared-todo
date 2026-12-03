declare const __PLUGIN_ID__: string;
declare const __PLUGIN_VERSION__: string;

declare module '*.scss';

interface Window {
    registerPlugin: (id: string, plugin: unknown) => void;
    PostUtils?: {
        formatText: (text: string, options: {siteURL: string}) => string;
        messageHtmlToComponent: (html: string) => import('react').ReactNode;
    };
    WebappUtils?: {
        browserHistory: {push: (path: string) => void};
    }
}
