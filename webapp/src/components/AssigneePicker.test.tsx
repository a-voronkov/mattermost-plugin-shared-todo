import React from 'react';
import {act, render, screen} from '@testing-library/react';

import type {ApiClient} from '../client';
import {getTranslator} from '../i18n';
import {AssigneePicker} from './AssigneePicker';

describe('AssigneePicker', () => {
    afterEach(() => {
        jest.useRealTimers();
    });

    it('marks bot members with a BOT tag', async () => {
        jest.useFakeTimers();
        const client = {
            getMembers: jest.fn().mockResolvedValue([{
                id: 'bot-1',
                username: 'buildbot',
                first_name: 'Build',
                last_name: 'Bot',
                nickname: '',
                is_bot: true,
            }]),
        } as unknown as ApiClient;

        render(<AssigneePicker channelId='channel-1' client={client} t={getTranslator('en')} onSelect={jest.fn()} onClose={jest.fn()}/>);
        await act(async () => {
            jest.advanceTimersByTime(250);
            await Promise.resolve();
        });

        expect(screen.getByText('BOT')).not.toBeNull();
    });
});
