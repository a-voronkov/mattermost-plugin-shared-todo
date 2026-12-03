Object.defineProperty(window, 'PostUtils', {
    configurable: true,
    value: {
        formatText: (text: string) => text,
        messageHtmlToComponent: (text: string) => text,
    },
});
