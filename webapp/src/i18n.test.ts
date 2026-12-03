import {getTranslator} from './i18n';

describe('getTranslator', () => {
    it('uses Russian for ru locales', () => {
        expect(getTranslator('ru-RU')('channel')).toBe('Канал');
    });

    it('uses English for other and missing locales', () => {
        expect(getTranslator('en-US')('channel')).toBe('Channel');
        expect(getTranslator(undefined)('channel')).toBe('Channel');
    });
});
