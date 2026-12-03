import React, {useEffect, useId, useMemo, useRef, useState} from 'react';

import type {Translator} from '../i18n';
import {buildTodoTree, flattenTodoTree} from '../tree';
import type {Todo} from '../types';

interface Props {
    todos: Todo[];
    excludedIds: Set<string>;
    t: Translator;
    onSelect: (todo: Todo) => void;
    onClose: () => void;
}

export function firstLine(message: string): string {
    return message.split(/\r?\n/, 1)[0]?.trim() || message.trim();
}

export function TodoPicker({todos, excludedIds, t, onSelect, onClose}: Props): React.ReactElement {
    const [term, setTerm] = useState('');
    // The highlighted option is tracked by todo id, so a refetch that reorders or shortens the
    // list cannot make Enter pick a different todo than the one shown highlighted.
    const [activeId, setActiveId] = useState('');
    const inputRef = useRef<HTMLInputElement>(null);
    const optionRefs = useRef<Array<HTMLButtonElement | null>>([]);
    const listboxId = useId();
    const options = useMemo(() => {
        const normalized = term.trim().toLocaleLowerCase();
        return flattenTodoTree(buildTodoTree(todos)).filter(({todo}) => (
            !excludedIds.has(todo.id) && (!normalized || todo.message.toLocaleLowerCase().includes(normalized))
        ));
    }, [excludedIds, term, todos]);

    const found = options.findIndex(({todo}) => todo.id === activeId);
    const active = found >= 0 ? found : 0;
    const setActive = (update: (index: number) => number) => setActiveId(options[update(active)]?.todo.id ?? '');

    useEffect(() => inputRef.current?.focus(), []);
    useEffect(() => {
        optionRefs.current[active]?.scrollIntoView?.({block: 'nearest'});
    }, [active, options.length]);

    const choose = (index: number) => {
        const option = options[index];
        if (option) {
            onSelect(option.todo);
            onClose();
        }
    };
    const onKeyDown = (event: React.KeyboardEvent<HTMLInputElement>) => {
        if (event.key === 'Escape') {
            event.preventDefault();
            onClose();
        } else if (event.key === 'ArrowDown' && options.length) {
            event.preventDefault();
            setActive((value) => (value + 1) % options.length);
        } else if (event.key === 'ArrowUp' && options.length) {
            event.preventDefault();
            setActive((value) => (value - 1 + options.length) % options.length);
        } else if (event.key === 'Enter' && options.length) {
            event.preventDefault();
            choose(active);
        }
    };
    const activeOption = options[active];

    return (
        <div className='shared-todo-picker shared-todo-todo-picker' role='dialog' aria-label={t('chooseTodo')}>
            <input
                ref={inputRef}
                role='combobox'
                aria-expanded='true'
                aria-controls={listboxId}
                aria-activedescendant={activeOption ? `${listboxId}-${activeOption.todo.id}` : undefined}
                value={term}
                placeholder={t('searchTodos')}
                onChange={(event) => setTerm(event.target.value)}
                onKeyDown={onKeyDown}
            />
            <div id={listboxId} className='shared-todo-picker__options' role='listbox'>
                {options.map(({todo, depth}, index) => (
                    <button
                        type='button'
                        id={`${listboxId}-${todo.id}`}
                        ref={(element) => { optionRefs.current[index] = element; }}
                        role='option'
                        aria-selected={index === active}
                        className={index === active ? 'active' : ''}
                        key={todo.id}
                        style={{paddingLeft: 12 + Math.min(depth, 9) * 14}}
                        title={firstLine(todo.message)}
                        onMouseEnter={() => setActiveId(todo.id)}
                        onClick={() => choose(index)}
                    >
                        <span className='shared-todo-picker__message'>{firstLine(todo.message)}</span>
                        <span className='shared-todo-picker__depth'>{t('todoDepth', {depth: depth + 1})}</span>
                    </button>
                ))}
                {!options.length && <div className='shared-todo-picker__empty'>{t('noTodosFound')}</div>}
            </div>
        </div>
    );
}
