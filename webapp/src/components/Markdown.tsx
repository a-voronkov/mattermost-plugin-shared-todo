import React from 'react';

interface Props {text: string; siteURL: string; className?: string}

export function Markdown({text, siteURL, className}: Props): React.ReactElement {
    let content: React.ReactNode = text;
    try {
        if (window.PostUtils) {
            content = window.PostUtils.messageHtmlToComponent(window.PostUtils.formatText(text, {siteURL}));
        }
    } catch {
        content = text;
    }
    return <div className={className}>{content}</div>;
}
