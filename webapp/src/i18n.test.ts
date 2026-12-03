import {getTranslator} from './i18n';

describe('getTranslator', () => {
    it('translates recurring controls and warnings in both languages', () => {
        expect(getTranslator('en')('showRecurring', {count: 3})).toBe('Show recurring (3)');
        expect(getTranslator('ru')('showRecurring', {count: 3})).toBe('Показать повторяющиеся (3)');
        expect(getTranslator('ru')('skipped', {date: '09:00', reason: getTranslator('ru')('skipPreviousActive')})).toBe('Пропущено 09:00: предыдущая задача ещё открыта');
        expect(getTranslator('ru')('weekdayMO')).toBe('Пн');
    });
    it('uses Russian for ru locales', () => {
        expect(getTranslator('ru-RU')('channel')).toBe('Канал');
        expect(getTranslator('ru-RU')('statusBlocked')).toBe('Заблокировано');
        expect(getTranslator('ru-RU')('revisionConflict')).toBe('Задачу успели изменить — показана актуальная версия');
    });

    it('uses English for other and missing locales', () => {
        expect(getTranslator('en-US')('channel')).toBe('Channel');
        expect(getTranslator(undefined)('channel')).toBe('Channel');
        expect(getTranslator('en-US')('commentsCount', {count: 2})).toBe('Comments: 2');
    });
});
