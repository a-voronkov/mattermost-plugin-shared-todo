import type {Todo} from './types';
import {isActive} from './status';
import {ancestorIds, buildTodoTree, canBeSubtaskOf, descendantIds, flattenTodoTree, level, subtreeHeight} from './tree';

const todo = (id: string, createAt: number, parentId = ''): Todo => ({
    id,
    channel_id: 'channel-1',
    parent_id: parentId || undefined,
    message: id,
    creator_id: 'user-1',
    status: 'open',
    revision: 1,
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

describe('canBeSubtaskOf', () => {
    it('rejects a cycle through a completed todo that the visible list would miss', () => {
        // A (open) > B (done) > C (open): with completed todos hidden, C looks like a root.
        const full = [todo('a', 1), {...todo('b', 2, 'a'), status: 'done' as const}, todo('c', 3, 'b')];
        expect(canBeSubtaskOf(full, 'a', 'c')).toBe(false);
        const visible = full.filter(isActive);
        expect(canBeSubtaskOf(visible, 'a', 'c')).toBe(true);
    });

    it('rejects no-ops, self and unknown parents', () => {
        const list = [todo('root', 1), todo('child', 2, 'root')];
        expect(canBeSubtaskOf(list, 'child', 'root')).toBe(false);
        expect(canBeSubtaskOf(list, 'root', 'root')).toBe(false);
        expect(canBeSubtaskOf(list, 'child', 'missing')).toBe(false);
        expect(canBeSubtaskOf(list, 'root', 'child')).toBe(false);
    });

    it('applies the server depth limit to the moved subtree', () => {
        const chain = Array.from({length: 9}, (_, index) => todo(`l${index + 1}`, index + 1, index ? `l${index}` : ''));
        const leaf = todo('leaf', 20);
        const pair = [todo('top', 21), todo('bottom', 22, 'top')];
        const all = [...chain, leaf, ...pair];
        expect(level(all, 'l9')).toBe(9);
        expect(subtreeHeight(all, 'top')).toBe(2);
        expect(canBeSubtaskOf(all, 'leaf', 'l9')).toBe(true); // level 10
        expect(canBeSubtaskOf(all, 'top', 'l9')).toBe(false); // would reach level 11
        expect(canBeSubtaskOf(all, 'top', 'l8')).toBe(true);
    });
});
