import {useEffect, useRef, useState} from 'react';
import type React from 'react';

// Shared by the split button and series menus. Native buttons keep Enter/Space behavior.
export function useMenu() {
    const [open, setOpen] = useState(false);
    const wrapperRef = useRef<HTMLDivElement>(null);
    const buttonRef = useRef<HTMLButtonElement>(null);
    const menuRef = useRef<HTMLDivElement>(null);
    useEffect(() => {
        if (!open) {
            return undefined;
        }
        menuRef.current?.querySelector<HTMLButtonElement>('button:not(:disabled)')?.focus();
        const outside = (event: MouseEvent) => {
            if (!wrapperRef.current?.contains(event.target as Node)) {
                setOpen(false);
            }
        };
        const keyboard = (event: KeyboardEvent) => {
            if (event.key === 'Escape') {
                event.preventDefault();
                setOpen(false);
                buttonRef.current?.focus();
            } else if (event.key === 'Tab') {
                setOpen(false);
            }
        };
        document.addEventListener('mousedown', outside);
        document.addEventListener('keydown', keyboard);
        return () => {
            document.removeEventListener('mousedown', outside);
            document.removeEventListener('keydown', keyboard);
        };
    }, [open]);
    const menuKeyDown = (event: React.KeyboardEvent<HTMLDivElement>) => {
        const buttons = Array.from(menuRef.current?.querySelectorAll<HTMLButtonElement>('button:not(:disabled)') ?? []);
        if (!buttons.length || !['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) {
            return;
        }
        event.preventDefault();
        const current = buttons.indexOf(document.activeElement as HTMLButtonElement);
        const next = event.key === 'Home' ? 0 : event.key === 'End' ? buttons.length - 1 :
            (current + (event.key === 'ArrowDown' ? 1 : -1) + buttons.length) % buttons.length;
        buttons[next]?.focus();
    };
    return {open, setOpen, wrapperRef, buttonRef, menuRef, menuKeyDown};
}
