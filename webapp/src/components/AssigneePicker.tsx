import React, {useEffect, useRef, useState} from 'react';

import {ApiClient} from '../client';
import type {Translator} from '../i18n';
import {displayName} from '../selectors';
import type {Member} from '../types';

interface Props {
    channelId: string;
    client: ApiClient;
    t: Translator;
    onSelect: (user: Member | undefined) => void;
    onClose: () => void;
}

export function AssigneePicker({channelId, client, t, onSelect, onClose}: Props): React.ReactElement {
    const [term, setTerm] = useState('');
    const [members, setMembers] = useState<Member[]>([]);
    const [active, setActive] = useState(0);
    const [error, setError] = useState('');
    const inputRef = useRef<HTMLInputElement>(null);

    useEffect(() => {
        inputRef.current?.focus();
        // A request already sent cannot be cancelled: once the term changes, its answer is for
        // a search the user no longer sees and must not replace the current one.
        let current = true;
        const timer = window.setTimeout(() => {
            void client.getMembers(channelId, term).then((result) => {
                if (current) {
                    setMembers(result);
                    setActive(0);
                    setError('');
                }
            }).catch((reason: unknown) => {
                if (current) {
                    setError(reason instanceof Error ? reason.message : String(reason));
                }
            });
        }, 250);
        return () => {
            current = false;
            window.clearTimeout(timer);
        };
    }, [channelId, client, term]);

    const options: Array<Member | undefined> = [undefined, ...members];
    const choose = (index: number) => {
        onSelect(options[index]);
        onClose();
    };
    const onKeyDown = (event: React.KeyboardEvent<HTMLInputElement>) => {
        if (event.key === 'Escape') {
            event.preventDefault();
            onClose();
        } else if (event.key === 'ArrowDown') {
            event.preventDefault();
            setActive((value) => (value + 1) % options.length);
        } else if (event.key === 'ArrowUp') {
            event.preventDefault();
            setActive((value) => (value - 1 + options.length) % options.length);
        } else if (event.key === 'Enter') {
            event.preventDefault();
            choose(active);
        }
    };

    return (
        <div className='shared-todo-picker' role='dialog' aria-label={t('assignee')}>
            <input ref={inputRef} value={term} placeholder={t('searchMembers')} onChange={(event) => setTerm(event.target.value)} onKeyDown={onKeyDown}/>
            {error && (
                <div className='shared-todo-inline-error'>
                    <span>{error}</span>
                    <button type='button' aria-label={t('dismiss')} onClick={() => setError('')}>×</button>
                </div>
            )}
            <div className='shared-todo-picker__options' role='listbox'>
                {options.map((user, index) => (
                    <button
                        type='button'
                        role='option'
                        aria-selected={index === active}
                        className={index === active ? 'active' : ''}
                        key={user?.id ?? 'nobody'}
                        onMouseEnter={() => setActive(index)}
                        onClick={() => choose(index)}
                    >
                        {user ? (
                            <>
                                <span>{displayName(user, t('someone'))} (@{user.username})</span>
                                {user.is_bot && <span className='shared-todo-bot-tag'>{t('bot')}</span>}
                            </>
                        ) : t('nobody')}
                    </button>
                ))}
            </div>
        </div>
    );
}
