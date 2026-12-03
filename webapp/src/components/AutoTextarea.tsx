import React, {useLayoutEffect, useRef} from 'react';

type Props = React.TextareaHTMLAttributes<HTMLTextAreaElement> & {textareaRef?: React.MutableRefObject<HTMLTextAreaElement | null>};

export function AutoTextarea({value, textareaRef, ...props}: Props): React.ReactElement {
    const localRef = useRef<HTMLTextAreaElement>(null);
    useLayoutEffect(() => {
        if (localRef.current) {
            localRef.current.style.height = 'auto';
            localRef.current.style.height = `${localRef.current.scrollHeight}px`;
        }
    }, [value]);
    return (
        <textarea
            ref={(element) => {
                localRef.current = element;
                if (textareaRef) {
                    textareaRef.current = element;
                }
            }}
            value={value}
            rows={1}
            {...props}
        />
    );
}
