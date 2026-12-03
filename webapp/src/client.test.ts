import {ApiClient} from './client';

describe('ApiClient', () => {
    beforeEach(() => {
        Object.defineProperty(document, 'cookie', {configurable: true, value: 'MMCSRF=csrf-token'});
    });

    it('adds the CSRF and requested-with headers to POST requests', async () => {
        const fetchMock = jest.fn().mockResolvedValue({ok: true, status: 201, text: async () => '{"id":"todo-1"}'});
        globalThis.fetch = fetchMock as unknown as typeof fetch;
        const client = new ApiClient('https://chat.example.test/mattermost');

        await client.createTodo('channel-1', {message: 'Do it'});

        expect(fetchMock).toHaveBeenCalledWith(
            '/mattermost/plugins/com.github.a-voronkov.shared-todo/api/v1/channels/channel-1/todos',
            expect.objectContaining({
                method: 'POST',
                headers: expect.objectContaining({
                    'X-CSRF-Token': 'csrf-token',
                    'X-Requested-With': 'XMLHttpRequest',
                }),
            }),
        );
    });

    it('throws the server error message for non-success responses', async () => {
        globalThis.fetch = jest.fn().mockResolvedValue({ok: false, status: 403, text: async () => '{"error":"No permission"}'}) as unknown as typeof fetch;
        const client = new ApiClient('');
        await expect(client.getTodos('channel-1', false)).rejects.toThrow('No permission');
    });
});
