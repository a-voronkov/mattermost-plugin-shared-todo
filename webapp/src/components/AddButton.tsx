import React, {useId} from 'react';

import type {Translator} from '../i18n';
import {useMenu} from './useMenu';

interface Props {t: Translator; onAdd: () => void; onRecurring: () => void}

export function AddButton({t, onAdd, onRecurring}: Props): React.ReactElement {
    const menu = useMenu();
    const id = useId();
    return (
        <div className='shared-todo-add-button' ref={menu.wrapperRef}>
            <button type='button' className='shared-todo-primary' aria-label={t('addTodo')} onClick={() => { menu.setOpen(false); onAdd(); }}>+ {t('addTodo')}</button>
            <button
                ref={menu.buttonRef}
                type='button'
                className='shared-todo-primary shared-todo-add-button__toggle'
                aria-label={t('moreAddOptions')}
                aria-haspopup='menu'
                aria-expanded={menu.open}
                aria-controls={id}
                onClick={() => menu.setOpen((open) => !open)}
                onKeyDown={(event) => {
                    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
                        event.preventDefault();
                        menu.setOpen(true);
                    }
                }}
            >▾</button>
            {menu.open && (
                <div ref={menu.menuRef} id={id} className='shared-todo-menu' role='menu' onKeyDown={menu.menuKeyDown}>
                    <button type='button' role='menuitem' onClick={() => { menu.setOpen(false); onRecurring(); }}>{t('addRecurring')}</button>
                </div>
            )}
        </div>
    );
}
