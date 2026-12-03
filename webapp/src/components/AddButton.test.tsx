import React from 'react';
import {fireEvent, render, screen} from '@testing-library/react';

import {getTranslator} from '../i18n';
import {AddButton} from './AddButton';

describe('AddButton', () => {
    it('keeps the main action and opens recurring from the split menu', () => {
        const onAdd = jest.fn();
        const onRecurring = jest.fn();
        render(<AddButton t={getTranslator('en')} onAdd={onAdd} onRecurring={onRecurring}/>);
        fireEvent.click(screen.getByRole('button', {name: 'Add todo'}));
        expect(onAdd).toHaveBeenCalledTimes(1);
        fireEvent.click(screen.getByRole('button', {name: 'More add options'}));
        const option = screen.getByRole('menuitem', {name: 'Add recurring todo…'});
        expect(document.activeElement).toBe(option);
        fireEvent.click(option);
        expect(onRecurring).toHaveBeenCalledTimes(1);
        expect(screen.queryByRole('menu')).toBeNull();
    });

    it('opens with the keyboard and closes on Escape and outside click', () => {
        render(<AddButton t={getTranslator('en')} onAdd={jest.fn()} onRecurring={jest.fn()}/>);
        const toggle = screen.getByRole('button', {name: 'More add options'});
        fireEvent.keyDown(toggle, {key: 'ArrowDown'});
        expect(screen.getByRole('menu')).not.toBeNull();
        fireEvent.keyDown(document, {key: 'Escape'});
        expect(screen.queryByRole('menu')).toBeNull();
        expect(document.activeElement).toBe(toggle);
        fireEvent.click(toggle);
        fireEvent.mouseDown(document.body);
        expect(screen.queryByRole('menu')).toBeNull();
    });
});
