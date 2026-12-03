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

    it('requests paginated channel and assigned views', async () => {
        const fetchMock = jest.fn().mockResolvedValue({ok: true, status: 200, text: async () => '{"todos":[],"total":0}'});
        globalThis.fetch = fetchMock as unknown as typeof fetch;
        const client = new ApiClient('');

        await client.getTodoPage('channel/1', 'closed', 40);
        await client.getAssigned(false, 20);

        expect(fetchMock).toHaveBeenNthCalledWith(1,
            '/plugins/com.github.a-voronkov.shared-todo/api/v1/channels/channel%2F1/todos?status=closed&limit=40&offset=0',
            expect.any(Object),
        );
        expect(fetchMock).toHaveBeenNthCalledWith(2,
            '/plugins/com.github.a-voronkov.shared-todo/api/v1/assigned?reminder=false&limit=20&offset=0',
            expect.any(Object),
        );
    });

    it('reads a limit past the per-request cap in consecutive pages', async () => {
        const todo = (id: string) => ({id, channel_id: 'channel-1', message: id, creator_id: 'u', status: 'done', revision: 1});
        const fetchMock = jest.fn().mockImplementation((url: string) => {
            const offset = Number(new URL(url, 'https://x.test').searchParams.get('offset'));
            // The second page repeats the last item of the first: it moved between the reads.
            const todos = offset === 0 ? [todo('a'), todo('b')] : [todo('b'), todo('c')];
            return Promise.resolve({ok: true, status: 200, text: async () => JSON.stringify({channel_id: 'channel-1', revision: 7, todos, total: 1500})});
        });
        globalThis.fetch = fetchMock as unknown as typeof fetch;

        const response = await new ApiClient('').getTodoPage('channel-1', 'closed', 1020);

        const base = '/plugins/com.github.a-voronkov.shared-todo/api/v1/channels/channel-1/todos?status=closed';
        expect(fetchMock).toHaveBeenCalledTimes(2);
        expect(fetchMock).toHaveBeenNthCalledWith(1, `${base}&limit=1000&offset=0`, expect.any(Object));
        expect(fetchMock).toHaveBeenNthCalledWith(2, `${base}&limit=20&offset=1000`, expect.any(Object));
        expect(response.todos.map((item) => item.id)).toEqual(['a', 'b', 'c']);
        expect(response.revision).toBe(7);
    });

    it('requests, adds, and deletes comments with encoded ids', async () => {
        const fetchMock = jest.fn().mockResolvedValue({ok: true, status: 200, text: async () => '{"comments":[],"total":0}'});
        globalThis.fetch = fetchMock as unknown as typeof fetch;
        const client = new ApiClient('');

        await client.getComments('channel/1', 'todo/1', 20);
        await client.addComment('channel/1', 'todo/1', 'Looks good');
        await client.deleteComment('channel/1', 'todo/1', 'comment/1');

        const base = '/plugins/com.github.a-voronkov.shared-todo/api/v1/channels/channel%2F1/todos/todo%2F1/comments';
        expect(fetchMock).toHaveBeenNthCalledWith(1, `${base}?limit=20&offset=0`, expect.any(Object));
        expect(fetchMock).toHaveBeenNthCalledWith(2, base, expect.objectContaining({method: 'POST', body: '{"message":"Looks good"}'}));
        expect(fetchMock).toHaveBeenNthCalledWith(3, `${base}/comment%2F1`, expect.objectContaining({method: 'DELETE'}));
    });
});
