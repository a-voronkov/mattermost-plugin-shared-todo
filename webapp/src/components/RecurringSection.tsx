import React, {useEffect, useId, useRef, useState} from 'react';

import {ApiError} from '../client';
import type {TranslationKey, Translator} from '../i18n';
import type {RecurringState, Series, UserProfile} from '../types';
import {firstLine} from './TodoPicker';
import {UserChip} from './UserChip';
import {useMenu} from './useMenu';

interface Props {
    count: number;
    state?: RecurringState;
    canWrite: boolean;
    siteURL: string;
    locale?: string;
    users: Record<string, UserProfile | undefined>;
    t: Translator;
    onToggle: (shown: boolean) => void;
    onRetry: () => void;
    onEdit: (series: Series) => void;
    onRun: (series: Series) => Promise<void>;
    onPause: (series: Series) => Promise<void>;
    onResume: (series: Series) => Promise<void>;
    onDelete: (series: Series) => Promise<void>;
}

const skipKeys: Record<string, TranslationKey> = {
    previous_active: 'skipPreviousActive', too_many_todos: 'skipTooManyTodos', channel_archived: 'skipChannelArchived', error: 'skipError',
};

function RecurringItem({series, highlighted, highlightVersion, ...props}: Omit<Props, 'count' | 'state' | 'onToggle' | 'onRetry'> & {series: Series; highlighted: boolean; highlightVersion: number}): React.ReactElement {
    const {t, canWrite, siteURL, users, locale, onEdit, onRun, onPause, onResume, onDelete} = props;
    const menu = useMenu();
    const menuId = useId();
    const [confirming, setConfirming] = useState(false);
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState('');
    const mounted = useRef(false);
    const inFlight = useRef(false);
    const itemRef = useRef<HTMLElement>(null);
    useEffect(() => {
        mounted.current = true;
        return () => { mounted.current = false; };
    }, []);
    useEffect(() => {
        if (highlighted) {
            itemRef.current?.scrollIntoView?.({block: 'nearest'});
            itemRef.current?.focus();
        }
    }, [highlighted, highlightVersion]);
    useEffect(() => {
        if (menu.open) {
            menu.menuRef.current?.querySelector<HTMLButtonElement>('button:not(:disabled)')?.focus();
        }
    }, [confirming, menu.open, menu.menuRef]);
    // The menu item that ran an action unmounts and the ⋮ button is disabled while it runs, so
    // keyboard focus falls to the page: give it back to the button once it is enabled again,
    // unless the user has moved on to something else meanwhile.
    const restoreFocus = useRef(false);
    useEffect(() => {
        if (!busy && restoreFocus.current) {
            restoreFocus.current = false;
            if (!document.activeElement || document.activeElement === document.body) {
                menu.buttonRef.current?.focus();
            }
        }
    }, [busy, menu.buttonRef]);
    const run = async (write: () => Promise<void>) => {
        if (inFlight.current) {
            return;
        }
        restoreFocus.current = true;
        inFlight.current = true;
        setBusy(true);
        setError('');
        menu.setOpen(false);
        setConfirming(false);
        try {
            await write();
        } catch (reason) {
            if (mounted.current) {
                setError(reason instanceof ApiError && reason.code === 'previous_active' ? t('previousActive') :
                    reason instanceof ApiError && reason.code === 'revision_mismatch' ? t('recurringActionConflict') :
                        reason instanceof Error ? reason.message : String(reason));
            }
        } finally {
            inFlight.current = false;
            if (mounted.current) {
                setBusy(false);
            }
        }
    };
    const date = (timestamp: number) => new Date(timestamp).toLocaleString(locale);
    const next = series.next_at || series.next[0];
    return (
        <article ref={itemRef} tabIndex={-1} aria-label={firstLine(series.message)} className={`shared-todo-recurring-item${highlighted ? ' shared-todo-recurring-item--highlighted' : ''}`}>
            <div className='shared-todo-recurring-item__body'>
                <strong>{firstLine(series.message)}</strong>
                <div>{series.summary}</div>
                <div className='shared-todo-recurring-item__next'>{series.paused ? t('paused') : next ? t('nextOccurrence', {date: date(next)}) : t('finished')}</div>
                {Boolean(series.last_skipped_at && series.last_skipped_at === series.last_at) && <div className='shared-todo-recurring-item__warning'>{t('skipped', {date: date(series.last_skipped_at ?? 0), reason: t(skipKeys[series.last_skip_reason ?? ''] ?? 'skipError')})}</div>}
                <UserChip user={series.assignee_id ? users[series.assignee_id] : undefined} userId={series.assignee_id} siteURL={siteURL} t={t} disabled={true}/>
                {error && <div className='shared-todo-inline-error' role='alert'><span>{error}</span><button type='button' aria-label={t('dismiss')} onClick={() => setError('')}>×</button></div>}
            </div>
            {canWrite && (
                <div className='shared-todo-menu-wrap' ref={menu.wrapperRef}>
                    <button ref={menu.buttonRef} type='button' className='shared-todo-item__dots' aria-label={t('recurringActions')} aria-haspopup='menu' aria-controls={menuId} aria-expanded={menu.open} disabled={busy} onClick={() => { setConfirming(false); menu.setOpen((open) => !open); }} onKeyDown={(event) => {
                        if (event.key === 'ArrowDown' || event.key === 'ArrowUp') { event.preventDefault(); setConfirming(false); menu.setOpen(true); }
                    }}>⋮</button>
                    {menu.open && (
                        <div id={menuId} className='shared-todo-menu' ref={menu.menuRef} role='menu' onKeyDown={menu.menuKeyDown}>
                            {confirming ? (
                                <div className='shared-todo-delete-confirm'>
                                    <span>{t('deleteSeriesQuestion')}</span>
                                    <button type='button' role='menuitem' onClick={() => setConfirming(false)}>{t('cancel')}</button>
                                    <button type='button' role='menuitem' className='danger' onClick={() => void run(() => onDelete(series))}>{t('confirmDelete')}</button>
                                </div>
                            ) : (
                                <>
                                    <button type='button' role='menuitem' onClick={() => { menu.setOpen(false); onEdit(series); }}>{t('edit')}</button>
                                    <button type='button' role='menuitem' onClick={() => void run(() => onRun(series))}>{t('createNow')}</button>
                                    <button type='button' role='menuitem' onClick={() => void run(() => series.paused ? onResume(series) : onPause(series))}>{t(series.paused ? 'resume' : 'pause')}</button>
                                    {series.can_delete && <button type='button' role='menuitem' className='danger' onClick={() => setConfirming(true)}>{t('delete')}</button>}
                                </>
                            )}
                        </div>
                    )}
                </div>
            )}
        </article>
    );
}

export function RecurringSection({count, state, onToggle, onRetry, ...props}: Props): React.ReactElement | null {
    const id = useId();
    if (!count && !props.canWrite) {
        return null;
    }
    return (
        <section className='shared-todo-recurring'>
            <button type='button' className='shared-todo-show-more' aria-expanded={Boolean(state?.shown)} aria-controls={id} onClick={() => onToggle(!state?.shown)}>{props.t(state?.shown ? 'hideRecurring' : 'showRecurring', {count})}</button>
            {state?.shown && (
                <div id={id}>
                    {state.error && <div className='shared-todo-error' role='alert'><span>{state.error}</span><button type='button' onClick={onRetry}>{props.t('retry')}</button></div>}
                    {state.loading && !state.loaded && <div className='shared-todo-state'>{props.t('loading')}</div>}
                    {!state.loading && state.loaded && !state.series.length && <div className='shared-todo-state'>{props.t('emptyRecurring')}</div>}
                    {state.series.map((series) => <RecurringItem key={series.id} series={series} highlighted={state.highlightedId === series.id} highlightVersion={state.highlightVersion} {...props}/>)}
                </div>
            )}
        </section>
    );
}
