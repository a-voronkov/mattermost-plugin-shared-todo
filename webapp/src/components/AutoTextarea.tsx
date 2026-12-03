import React, {useLayoutEffect, useRef} from 'react';

type Props = React.TextareaHTMLAttributes<HTMLTextAreaElement>;

export function AutoTextarea({value, ...props}: Props): React.ReactElement {
    const ref = useRef<HTMLTextAreaElement>(null);
    useLayoutEffect(() => {
        if (ref.current) {
            ref.current.style.height = 'auto';
            ref.current.style.height = `${ref.current.scrollHeight}px`;
        }
    }, [value]);
    return <textarea ref={ref} value={value} rows={1} {...props}/>;
}
