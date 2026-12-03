import React, {useEffect, useMemo, useRef, useState} from 'react';

import {ApiClient} from '../client';
import type {Translator} from '../i18n';
import type {CreateTodoInput, UserProfile} from '../types';
import {AssigneePicker} from './AssigneePicker';
import {AutoTextarea} from './AutoTextarea';
import {UserChip} from './UserChip';

interface Props {
    channelId: string;
    siteURL: string;
    prefillMessage: string;
    postId: string;
    parentId: string;
    parentMessage?: string;
    users: Record<string, UserProfile | undefined>;
    t: Translator;
    onSubmit: (input: CreateTodoInput) => Promise<void>;
    onClose: () => void;
    onClearParent: () => void;
}

export function AddTodoForm({channelId, siteURL, prefillMessage, postId, parentId, parentMessage, users, t, onSubmit, onClose, onClearParent}: Props): React.ReactElement {
    const [message, setMessage] = useState(prefillMessage);
    const [description, setDescription] = useState('');
    const [assigneeId, setAssigneeId] = useState('');
    const [reply, setReply] = useState(Boolean(postId));
    const [pickerOpen, setPickerOpen] = useState(false);
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState('');
    const client = useMemo(() => new ApiClient(siteURL), [siteURL]);

    // Guards the keyboard path too: Enter (or key repeat) while a request is pending would
    // otherwise create the todo again, with its notifications.
    const inFlight = useRef(false);
    // The form closes itself after a submission only while it is still on screen: if it was
    // closed meanwhile or replaced by a draft for another post, closing now would discard that.
    const mounted = useRef(false);
    useEffect(() => {
        mounted.current = true;
        return () => {
            mounted.current = false;
        };
    }, []);
    const submit = async () => {
        if (inFlight.current) {
            return;
        }
        if (!message.trim()) {
            setError(t('requiredMessage'));
            return;
        }
        inFlight.current = true;
        setBusy(true);
        setError('');
        try {
            await onSubmit({
                message: message.trim(),
                description: description.trim() || undefined,
                assignee_id: assigneeId || undefined,
                parent_id: parentId || undefined,
                post_id: postId || undefined,
                reply_to_thread: postId ? reply : undefined,
            });
            if (mounted.current) {
                onClose();
            }
        } catch (reason) {
            if (mounted.current) {
                setError(reason instanceof Error ? reason.message : String(reason));
            }
        } finally {
            inFlight.current = false;
            if (mounted.current) {
                setBusy(false);
            }
        }
    };
    const onKeyDown = (event: React.KeyboardEvent<HTMLTextAreaElement>) => {
        if (event.key === 'Escape') {
            event.preventDefault();
            onClose();
        } else if (event.key === 'Enter' && !event.shiftKey) {
            event.preventDefault();
            void submit();
        }
    };

    return (
        <div className='shared-todo-add-form'>
            {parentId && (
                <div className='shared-todo-add-form__parent'>
                    <span>{t('subtaskOf', {parent: parentMessage || t('unknownTodo')})}</span>
                    <button type='button' aria-label={t('clearParent')} onClick={onClearParent}>×</button>
                </div>
            )}
            <AutoTextarea autoFocus={true} value={message} maxLength={4000} placeholder={t('message')} aria-label={t('message')} onChange={(event) => setMessage(event.target.value)} onKeyDown={onKeyDown}/>
            <AutoTextarea value={description} maxLength={16000} placeholder={t('description')} aria-label={t('description')} onChange={(event) => setDescription(event.target.value)} onKeyDown={onKeyDown}/>
            <div className='shared-todo-add-form__assignee'>
                <UserChip user={users[assigneeId]} userId={assigneeId} siteURL={siteURL} t={t} disabled={busy} onClick={() => setPickerOpen((open) => !open)}/>
                {pickerOpen && <AssigneePicker channelId={channelId} client={client} t={t} onClose={() => setPickerOpen(false)} onSelect={(user) => setAssigneeId(user?.id ?? '')}/>}
            </div>
            {postId && (
                <label className='shared-todo-thread-option'>
                    <input type='checkbox' checked={reply} onChange={(event) => setReply(event.target.checked)}/>
                    {t('replyInThread')}
                </label>
            )}
            {error && (
                <div className='shared-todo-inline-error'>
                    <span>{error}</span>
                    <button type='button' aria-label={t('dismiss')} onClick={() => setError('')}>×</button>
                </div>
            )}
            <div className='shared-todo-form__actions'>
                <button type='button' disabled={busy} onClick={onClose}>{t('cancel')}</button>
                <button type='button' className='primary' disabled={busy} onClick={() => void submit()}>{t('submit')}</button>
            </div>
        </div>
    );
}
