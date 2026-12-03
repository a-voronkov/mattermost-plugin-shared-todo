import {getTranslator} from './i18n';

describe('getTranslator', () => {
    it('uses Russian for ru locales', () => {
        expect(getTranslator('ru-RU')('channel')).toBe('Канал');
        expect(getTranslator('ru-RU')('statusBlocked')).toBe('Заблокировано');
        expect(getTranslator('ru-RU')('revisionConflict')).toBe('Задачу успели изменить — показана актуальная версия');
    });

    it('uses English for other and missing locales', () => {
        expect(getTranslator('en-US')('channel')).toBe('Channel');
        expect(getTranslator(undefined)('channel')).toBe('Channel');
        expect(getTranslator('en-US')('showCompleted', {count: 2})).toBe('Show closed (2)');
    });
});
