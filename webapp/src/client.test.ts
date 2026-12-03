import {ApiClient} from './client';

describe('ApiClient', () => {
    beforeEach(() => {
        Object.defineProperty(document, 'cookie', {configurable: true, value: 'MMCSRF=csrf-token'});
    });

    it('adds the CSRF and requested-with headers to POST requests', async () => {
        const fetchMock = jest.fn().mockResolvedValue({ok: true, status: 201, text: async () => '{"id":"todo-1"}'});
        globalThis.fetch = fetchMock as unknown as typeof fetch;
        const client = new ApiClient('https://chat.example.test/mattermost');

        await client.createTodo('channel-1', {message: 'Do it', parent_id: 'parent-1'});

        expect(fetchMock).toHaveBeenCalledWith(
            '/mattermost/plugins/com.github.a-voronkov.shared-todo/api/v1/channels/channel-1/todos',
            expect.objectContaining({
                method: 'POST',
                headers: expect.objectContaining({
                    'X-CSRF-Token': 'csrf-token',
                    'X-Requested-With': 'XMLHttpRequest',
                }),
                body: '{"message":"Do it","parent_id":"parent-1"}',
            }),
        );
    });

    it('throws the server error message for non-success responses', async () => {
        globalThis.fetch = jest.fn().mockResolvedValue({ok: false, status: 403, text: async () => '{"error":"No permission"}'}) as unknown as typeof fetch;
        const client = new ApiClient('');
        await expect(client.getTodos('channel-1', false)).rejects.toThrow('No permission');
    });

    it('exposes structured server error details', async () => {
        const current = {id: 'todo-1', status: 'in_progress', revision: 4};
        globalThis.fetch = jest.fn().mockResolvedValue({
            ok: false,
            status: 409,
            text: async () => JSON.stringify({error: 'Revision mismatch', code: 'revision_mismatch', todo: current}),
        }) as unknown as typeof fetch;
        const client = new ApiClient('');

        const request = client.editTodo('channel-1', 'todo-1', {message: 'New', expected_revision: 3});

        await expect(request).rejects.toMatchObject({
            message: 'Revision mismatch',
            status: 409,
            code: 'revision_mismatch',
            todo: current,
        });
    });

    it('posts status changes with a reason and expected revision', async () => {
        const fetchMock = jest.fn().mockResolvedValue({ok: true, status: 200, text: async () => '{"id":"todo-1"}'});
        globalThis.fetch = fetchMock as unknown as typeof fetch;
        const client = new ApiClient('');

        await client.setStatus('channel-1', 'todo-1', 'blocked', 'Waiting for review', 7);

        expect(fetchMock).toHaveBeenCalledWith(
            '/plugins/com.github.a-voronkov.shared-todo/api/v1/channels/channel-1/todos/todo-1/status',
            expect.objectContaining({
                method: 'POST',
                body: '{"status":"blocked","blocked_reason":"Waiting for review","expected_revision":7}',
            }),
        );
    });

    it('sends parent and auto-complete updates to the subtask endpoints', async () => {
        const fetchMock = jest.fn().mockResolvedValue({ok: true, status: 200, text: async () => '{"id":"todo-1"}'});
        globalThis.fetch = fetchMock as unknown as typeof fetch;
        const client = new ApiClient('');

        await client.editTodo('channel-1', 'todo-1', {auto_complete: true, expected_revision: 7});
        await client.setParent('channel-1', 'todo-1', 'parent-1');

        expect(fetchMock).toHaveBeenNthCalledWith(1,
            '/plugins/com.github.a-voronkov.shared-todo/api/v1/channels/channel-1/todos/todo-1',
            expect.objectContaining({method: 'PATCH', body: '{"auto_complete":true,"expected_revision":7}'}),
        );
        expect(fetchMock).toHaveBeenNthCalledWith(2,
            '/plugins/com.github.a-voronkov.shared-todo/api/v1/channels/channel-1/todos/todo-1/parent',
            expect.objectContaining({method: 'POST', body: '{"parent_id":"parent-1"}'}),
        );
    });
});
