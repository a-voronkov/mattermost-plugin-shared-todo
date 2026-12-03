import React, {useEffect, useMemo, useRef, useState} from 'react';

import {ApiClient, ApiError} from '../client';
import type {Translator, TranslationKey} from '../i18n';
import type {Freq, Schedule, SchedulePreview, Series, SeriesInput, UserProfile, Weekday} from '../types';
import {AssigneePicker} from './AssigneePicker';
import {AutoTextarea} from './AutoTextarea';
import {UserChip} from './UserChip';

export type RecurringFormInput = Partial<SeriesInput> & {expected_revision?: number};
interface Props {
    channelId: string;
    siteURL: string;
    currentUser?: UserProfile;
    locale?: string;
    users: Record<string, UserProfile | undefined>;
    series?: Series;
    t: Translator;
    // Saves the form; the caller also closes it, which the form cannot do once unmounted.
    onSubmit: (input: RecurringFormInput) => Promise<unknown>;
    onClose: () => void;
}

const weekdays: Weekday[] = ['MO', 'TU', 'WE', 'TH', 'FR', 'SA', 'SU'];
const weekdayKeys: Record<Weekday, TranslationKey> = {MO: 'weekdayMO', TU: 'weekdayTU', WE: 'weekdayWE', TH: 'weekdayTH', FR: 'weekdayFR', SA: 'weekdaySA', SU: 'weekdaySU'};

function sameSchedule(left: Schedule, right: Schedule): boolean {
    // List order and object insertion order do not change a schedule. Keep calendar
    // validation on the server, but avoid resetting next_at for a reverted edit.
    const values = (items?: Array<string | number>) => JSON.stringify([...new Set(items ?? [])].sort());
    return left.freq === right.freq && left.interval === right.interval &&
        left.timezone === right.timezone && left.start === right.start && (left.until || '') === (right.until || '') &&
        values(left.times) === values(right.times) && values(left.weekdays) === values(right.weekdays) &&
        values(left.month_days) === values(right.month_days) &&
        left.month_nth?.ordinal === right.month_nth?.ordinal && left.month_nth?.weekday === right.month_nth?.weekday;
}

function weekdayToday(timezone: string): Weekday {
    try {
        const day = new Intl.DateTimeFormat('en', {weekday: 'short', timeZone: timezone || undefined}).format(new Date());
        return weekdays[['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'].indexOf(day)] ?? 'MO';
    } catch {
        // An invalid draft zone is reported by the preview; it must not break editing.
        return weekdays[(new Date().getDay() + 6) % 7] ?? 'MO';
    }
}

function defaultSchedule(user?: UserProfile): Schedule {
    const zone = user?.timezone;
    const automatic = zone?.useAutomaticTimezone === true || zone?.useAutomaticTimezone === 'true';
    const browserTimezone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
    let timezone = (automatic ? zone?.automaticTimezone : zone?.manualTimezone) || browserTimezone;
    const dateParts = (timeZone: string) => new Intl.DateTimeFormat('en', {timeZone, year: 'numeric', month: '2-digit', day: '2-digit'}).formatToParts(new Date());
    let parts: Intl.DateTimeFormatPart[];
    try {
        parts = dateParts(timezone);
    } catch {
        timezone = browserTimezone;
        parts = dateParts(timezone);
    }
    const part = (name: string) => parts.find((item) => item.type === name)?.value ?? '';
    return {freq: 'daily', interval: 1, times: ['09:00'], timezone, start: `${part('year')}-${part('month')}-${part('day')}`};
}

export function RecurringForm({channelId, siteURL, currentUser, locale, users, series, t, onSubmit, onClose}: Props): React.ReactElement {
    // Keep the revision and schedule the editor opened, even if a WebSocket refresh arrives.
    const [baseline] = useState(series);
    const [message, setMessage] = useState(series?.message ?? '');
    const [description, setDescription] = useState(series?.description ?? '');
    const [assigneeId, setAssigneeId] = useState(series?.assignee_id ?? '');
    const [autoComplete, setAutoComplete] = useState(Boolean(series?.auto_complete));
    const [schedule, setSchedule] = useState<Schedule>(() => series?.schedule ?? defaultSchedule(currentUser));
    const [intervalDraft, setIntervalDraft] = useState(() => String(series?.schedule.interval ?? 1));
    const [time, setTime] = useState('');
    const [pickerOpen, setPickerOpen] = useState(false);
    const [preview, setPreview] = useState<SchedulePreview>();
    const [previewError, setPreviewError] = useState('');
    const [previewLoading, setPreviewLoading] = useState(true);
    const [error, setError] = useState('');
    const [busy, setBusy] = useState(false);
    const inFlight = useRef(false);
    const mounted = useRef(false);
    const client = useMemo(() => new ApiClient(siteURL), [siteURL]);
    useEffect(() => {
        mounted.current = true;
        return () => { mounted.current = false; };
    }, []);
    useEffect(() => {
        let current = true;
        setPreview(undefined);
        setPreviewError('');
        setPreviewLoading(true);
        const timer = window.setTimeout(() => {
            void client.previewSchedule(schedule).then((response) => {
                if (current) {
                    setPreview(response);
                }
            }).catch((reason: unknown) => {
                if (current) {
                    setPreviewError(reason instanceof Error ? reason.message : String(reason));
                }
            }).finally(() => {
                if (current) {
                    setPreviewLoading(false);
                }
            });
        }, 400);
        return () => { current = false; window.clearTimeout(timer); };
    }, [client, schedule]);

    const todayWeekday = weekdayToday(schedule.timezone);
    const changeFreq = (freq: Freq) => setSchedule((previous) => ({
        freq, interval: previous.interval, times: previous.times, timezone: previous.timezone, start: previous.start, until: previous.until,
        ...(freq === 'weekly' ? {weekdays: [todayWeekday]} : {}),
        ...(freq === 'monthly' ? {month_days: [Number(previous.start.slice(-2)) || 1]} : {}),
    }));
    const submit = async () => {
        if (inFlight.current) {
            return;
        }
        if (!message.trim()) {
            setError(t('requiredMessage'));
            return;
        }
        // An edit sends only what changed: the server checks every field it is sent again, so
        // resending an assignee who has since left the channel would refuse an unrelated fix.
        const fields: RecurringFormInput = {message: message.trim(), description: description.trim(), assignee_id: assigneeId, auto_complete: autoComplete};
        const input: RecurringFormInput = baseline ? {} : {...fields, schedule};
        if (baseline) {
            if (fields.message !== baseline.message) {
                input.message = fields.message;
            }
            if (fields.description !== (baseline.description ?? '')) {
                input.description = fields.description;
            }
            if (assigneeId !== (baseline.assignee_id ?? '')) {
                input.assignee_id = assigneeId;
            }
            if (autoComplete !== Boolean(baseline.auto_complete)) {
                input.auto_complete = autoComplete;
            }
            if (!sameSchedule(schedule, baseline.schedule)) {
                input.schedule = schedule;
            }
            if (Object.keys(input).length === 0) {
                onClose();
                return;
            }
            input.expected_revision = baseline.revision;
        }
        inFlight.current = true;
        setBusy(true);
        setError('');
        try {
            await onSubmit(input);
            if (mounted.current) {
                onClose();
            }
        } catch (reason) {
            if (mounted.current) {
                setError(reason instanceof ApiError && reason.code === 'revision_mismatch' ? t('recurringConflict') :
                    reason instanceof ApiError && reason.code === 'too_many_series' ? t('tooManySeries') :
                        reason instanceof Error ? reason.message : String(reason));
            }
        } finally {
            inFlight.current = false;
            if (mounted.current) {
                setBusy(false);
            }
        }
    };
    const weekdayOptions = weekdays.map((day) => <option value={day} key={day}>{t(weekdayKeys[day])}</option>);
    const toggleDay = (day: number) => setSchedule((previous) => ({...previous, month_days: previous.month_days?.includes(day) ? previous.month_days.filter((value) => value !== day) : [...(previous.month_days ?? []), day]}));
    const addTime = () => {
        if (/^([01]\d|2[0-3]):[0-5]\d$/.test(time) && !schedule.times.includes(time) && schedule.times.length < 24) {
            setSchedule({...schedule, times: [...schedule.times, time].sort()});
            setTime('');
        }
    };

    return (
        <form
            className='shared-todo-add-form shared-todo-recurring-form'
            aria-label={t(baseline ? 'editRecurring' : 'addRecurring')}
            onSubmit={(event) => { event.preventDefault(); void submit(); }}
            onKeyDown={(event) => {
                if (event.defaultPrevented) {
                    return;
                }
                if (event.key === 'Escape') {
                    event.preventDefault();
                    onClose();
                } else if (event.key === 'Enter' && !event.shiftKey && event.target instanceof HTMLTextAreaElement) {
                    event.preventDefault();
                    void submit();
                }
            }}
        >
            <fieldset disabled={busy}>
                <legend>{t(baseline ? 'editRecurring' : 'addRecurring')}</legend>
                <AutoTextarea autoFocus={true} value={message} maxLength={4000} placeholder={t('message')} aria-label={t('message')} onChange={(event) => setMessage(event.target.value)}/>
                <AutoTextarea value={description} maxLength={16000} placeholder={t('description')} aria-label={t('description')} onChange={(event) => setDescription(event.target.value)}/>
                <div className='shared-todo-add-form__assignee'>
                    <UserChip user={users[assigneeId]} userId={assigneeId} siteURL={siteURL} t={t} disabled={busy} onClick={() => setPickerOpen((open) => !open)}/>
                    {pickerOpen && <AssigneePicker channelId={channelId} client={client} t={t} onClose={() => setPickerOpen(false)} onSelect={(user) => setAssigneeId(user?.id ?? '')}/>}
                </div>
                <label className='shared-todo-auto-option'><input type='checkbox' checked={autoComplete} onChange={(event) => setAutoComplete(event.target.checked)}/>{t('autoComplete')}</label>
                <div className='shared-todo-recurring-form__repeat'>
                    <label>{t('repeatEvery')}<input
                        type='number'
                        min={1}
                        max={99}
                        step={1}
                        value={intervalDraft}
                        onChange={(event) => {
                            // The draft may be empty or partial while typing; the schedule only
                            // takes a whole number the server accepts.
                            const value = event.target.value;
                            setIntervalDraft(value);
                            const interval = Number(value);
                            if (value !== '' && Number.isInteger(interval) && interval >= 1 && interval <= 99) {
                                setSchedule((previous) => ({...previous, interval}));
                            }
                        }}
                        onBlur={() => setIntervalDraft(String(schedule.interval))}
                    /></label>
                    <select aria-label={t('frequency')} value={schedule.freq} onChange={(event) => changeFreq(event.target.value as Freq)}>
                        <option value='daily'>{t('day')}</option><option value='weekly'>{t('week')}</option><option value='monthly'>{t('month')}</option>
                    </select>
                </div>
                {schedule.freq === 'weekly' && (
                    <div className='shared-todo-recurring-form__toggles' role='group' aria-label={t('weekdays')}>
                        {weekdays.map((day) => <button type='button' key={day} aria-pressed={Boolean(schedule.weekdays?.includes(day))} onClick={() => setSchedule({...schedule, weekdays: schedule.weekdays?.includes(day) ? schedule.weekdays.filter((value) => value !== day) : [...(schedule.weekdays ?? []), day]})}>{t(weekdayKeys[day])}</button>)}
                    </div>
                )}
                {schedule.freq === 'monthly' && (
                    <>
                        <label>{t('monthlyMode')}
                            <select value={schedule.month_nth ? 'weekday' : 'days'} onChange={(event) => setSchedule({...schedule,
                                month_days: event.target.value === 'days' ? [1] : undefined,
                                month_nth: event.target.value === 'weekday' ? {ordinal: 1, weekday: todayWeekday} : undefined,
                            })}><option value='days'>{t('onMonthDays')}</option><option value='weekday'>{t('onMonthWeekday')}</option></select>
                        </label>
                        {schedule.month_nth ? (
                            <div className='shared-todo-recurring-form__repeat'>
                                <label>{t('ordinal')}<select value={schedule.month_nth.ordinal} onChange={(event) => setSchedule({...schedule, month_nth: {ordinal: Number(event.target.value), weekday: schedule.month_nth?.weekday ?? 'MO'}})}>
                                    {([['1', 'first'], ['2', 'second'], ['3', 'third'], ['4', 'fourth'], ['-1', 'last']] as const).map(([value, key]) => <option value={value} key={value}>{t(key)}</option>)}
                                </select></label>
                                <label>{t('weekday')}<select value={schedule.month_nth.weekday} onChange={(event) => setSchedule({...schedule, month_nth: {ordinal: schedule.month_nth?.ordinal ?? 1, weekday: event.target.value as Weekday}})}>{weekdayOptions}</select></label>
                            </div>
                        ) : (
                            <div className='shared-todo-recurring-form__toggles' role='group' aria-label={t('monthDays')}>
                                {Array.from({length: 31}, (_, index) => index + 1).map((day) => <button type='button' key={day} aria-label={t('monthDay', {day})} aria-pressed={Boolean(schedule.month_days?.includes(day))} onClick={() => toggleDay(day)}>{day}</button>)}
                                <button type='button' aria-pressed={Boolean(schedule.month_days?.includes(-1))} onClick={() => toggleDay(-1)}>{t('lastDay')}</button>
                            </div>
                        )}
                    </>
                )}
                <div className='shared-todo-recurring-form__times' role='group' aria-label={t('times')}>
                    {schedule.times.map((value) => <span key={value} className='shared-todo-recurring-form__time'>{value}<button type='button' aria-label={t('removeTime', {time: value})} onClick={() => setSchedule({...schedule, times: schedule.times.filter((item) => item !== value)})}>×</button></span>)}
                    <input
                        type='time'
                        aria-label={t('timeToAdd')}
                        value={time}
                        onChange={(event) => setTime(event.target.value)}
                        onKeyDown={(event) => {
                            // Enter adds the time; it must not submit the form without it.
                            if (event.key === 'Enter') {
                                event.preventDefault();
                                addTime();
                            }
                        }}
                    />
                    <button type='button' aria-label={t('addTime')} disabled={!time || schedule.times.length >= 24 || schedule.times.includes(time)} onClick={addTime}>+ {t('addTime')}</button>
                </div>
                <label>{t('timezone')}<input value={schedule.timezone} onChange={(event) => setSchedule({...schedule, timezone: event.target.value})}/></label>
                <label>{t('startDate')}<input type='date' value={schedule.start} onChange={(event) => setSchedule({...schedule, start: event.target.value})}/></label>
                <label>{t('untilDate')}<input type='date' value={schedule.until ?? ''} min={schedule.start || undefined} onChange={(event) => setSchedule({...schedule, until: event.target.value || undefined})}/></label>
            </fieldset>
            <div className='shared-todo-recurring-form__preview' role='status' aria-label={t('schedulePreview')} aria-live='polite' aria-busy={previewLoading}>
                {previewLoading && t('loading')}
                {preview && <><div>{preview.summary}</div><ul>{preview.next.map((date) => <li key={date}>{new Date(date).toLocaleString(locale ?? currentUser?.locale)}</li>)}</ul></>}
            </div>
            {previewError && <div className='shared-todo-inline-error' role='alert'>{previewError}</div>}
            {error && <div className='shared-todo-inline-error' role='alert'>{error}</div>}
            <div className='shared-todo-form__actions'>
                <button type='button' disabled={busy} onClick={onClose}>{t('cancel')}</button>
                <button type='submit' className='primary' disabled={busy}>{t(baseline ? 'save' : 'submit')}</button>
            </div>
        </form>
    );
}
