import type {Todo} from './types';
import {ancestorIds, buildTodoTree, descendantIds, flattenTodoTree} from './tree';

const todo = (id: string, createAt: number, parentId = ''): Todo => ({
    id,
    channel_id: 'channel-1',
    parent_id: parentId || undefined,
    message: id,
    creator_id: 'user-1',
    status: 'open',
    create_at: createAt,
    update_at: createAt,
    can_delete: false,
    subtask_count: 0,
    subtask_done_count: 0,
});

describe('buildTodoTree', () => {
    it('keeps root server order and sorts siblings oldest first', () => {
        const tree = buildTodoTree([
            todo('root-new', 50),
            todo('child-new', 40, 'root-new'),
            todo('root-old', 10),
            todo('child-old', 20, 'root-new'),
        ]);

        expect(tree.map((node) => node.todo.id)).toEqual(['root-new', 'root-old']);
        expect(tree[0]?.children.map((node) => node.todo.id)).toEqual(['child-old', 'child-new']);
    });

    it('promotes an orphan to a root in server order', () => {
        const tree = buildTodoTree([todo('root', 30), todo('orphan', 20, 'hidden-parent')]);
        expect(tree.map((node) => node.todo.id)).toEqual(['root', 'orphan']);
    });

    it('guards cycles and emits every todo once', () => {
        const flat = flattenTodoTree(buildTodoTree([
            todo('a', 10, 'b'),
            todo('b', 20, 'a'),
            todo('self', 30, 'self'),
        ]));
        expect(flat.map((node) => node.todo.id).sort()).toEqual(['a', 'b', 'self']);
    });

    it('records depth for a ten-level tree', () => {
        const todos = Array.from({length: 10}, (_, index) => todo(`level-${index + 1}`, index + 1, index ? `level-${index}` : ''));
        const flat = flattenTodoTree(buildTodoTree(todos));
        expect(flat.map((node) => node.depth)).toEqual([0, 1, 2, 3, 4, 5, 6, 7, 8, 9]);
    });
});

describe('todo picker exclusions', () => {
    const todos = [todo('root', 1), todo('child', 2, 'root'), todo('grandchild', 3, 'child'), todo('sibling', 4, 'root')];

    it('finds ancestors to exclude when adding an existing subtask', () => {
        expect([...ancestorIds(todos, 'grandchild')]).toEqual(['child', 'root']);
    });

    it('finds descendants to exclude when choosing a parent', () => {
        expect([...descendantIds(todos, 'root')].sort()).toEqual(['child', 'grandchild', 'sibling']);
    });
});
