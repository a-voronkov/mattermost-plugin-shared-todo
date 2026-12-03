import React from 'react';

import type {Translator} from '../i18n';
import {displayName, siteURLPath} from '../selectors';
import type {UserProfile} from '../types';

interface Props {
    user?: UserProfile;
    userId?: string;
    siteURL: string;
    t: Translator;
    disabled?: boolean;
    onClick?: () => void;
}

export function UserChip({user, userId, siteURL, t, disabled = false, onClick}: Props): React.ReactElement {
    const label = userId ? displayName(user, t('someone')) : t('unassigned');
    return (
        <button type='button' className='shared-todo-user-chip' disabled={disabled} onClick={onClick}>
            {userId && <img src={`${siteURLPath(siteURL)}/api/v4/users/${encodeURIComponent(userId)}/image`} alt=''/>}
            <span>{label}</span>
            {user?.is_bot && <span className='shared-todo-bot-tag'>{t('bot')}</span>}
        </button>
    );
}
