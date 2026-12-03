import type {Todo} from './types';

export interface TodoTreeNode {
    todo: Todo;
    children: TodoTreeNode[];
    depth: number;
}

export function buildTodoTree(todos: Todo[]): TodoTreeNode[] {
    const byId = new Map(todos.map((todo) => [todo.id, todo]));
    const childTodos = new Map<string, Todo[]>();
    for (const todo of todos) {
        if (todo.parent_id && todo.parent_id !== todo.id && byId.has(todo.parent_id)) {
            const children = childTodos.get(todo.parent_id) ?? [];
            children.push(todo);
            childTodos.set(todo.parent_id, children);
        }
    }
    for (const children of childTodos.values()) {
        children.sort((left, right) => left.create_at - right.create_at);
    }

    const visited = new Set<string>();
    const makeNode = (todo: Todo, depth: number, path: Set<string>): TodoTreeNode => {
        visited.add(todo.id);
        const nextPath = new Set(path).add(todo.id);
        const children = (childTodos.get(todo.id) ?? [])
            .filter((child) => !nextPath.has(child.id) && !visited.has(child.id))
            .map((child) => makeNode(child, depth + 1, nextPath));
        return {todo, children, depth};
    };

    const roots: TodoTreeNode[] = [];
    for (const todo of todos) {
        if (!todo.parent_id || todo.parent_id === todo.id || !byId.has(todo.parent_id)) {
            if (!visited.has(todo.id)) {
                roots.push(makeNode(todo, 0, new Set()));
            }
        }
    }
    // A corrupted cyclic component has no natural root. Promote its first server-ordered
    // item so every todo is rendered once and traversal can never loop.
    for (const todo of todos) {
        if (!visited.has(todo.id)) {
            roots.push(makeNode(todo, 0, new Set()));
        }
    }
    return roots;
}

export function flattenTodoTree(nodes: TodoTreeNode[]): TodoTreeNode[] {
    return nodes.flatMap((node) => [node, ...flattenTodoTree(node.children)]);
}

export function ancestorIds(todos: Todo[], todoId: string): Set<string> {
    const byId = new Map(todos.map((todo) => [todo.id, todo]));
    const result = new Set<string>();
    let current = byId.get(todoId);
    while (current?.parent_id && current.parent_id !== todoId && !result.has(current.parent_id)) {
        result.add(current.parent_id);
        current = byId.get(current.parent_id);
    }
    return result;
}

// The server's limit on nesting: a root todo is level 1.
export const MAX_TREE_DEPTH = 10;

// level is the todo's depth, 1 for a root todo (as on the server).
export function level(todos: Todo[], todoId: string): number {
    return ancestorIds(todos, todoId).size + 1;
}

// subtreeHeight is the number of levels of the todo's subtree, 1 without subtasks.
export function subtreeHeight(todos: Todo[], todoId: string): number {
    const children = new Map<string, string[]>();
    for (const todo of todos) {
        if (todo.parent_id) {
            children.set(todo.parent_id, [...(children.get(todo.parent_id) ?? []), todo.id]);
        }
    }
    const seen = new Set<string>();
    const height = (id: string): number => {
        if (seen.has(id)) {
            return 0;
        }
        seen.add(id);
        return 1 + Math.max(0, ...(children.get(id) ?? []).map(height));
    };
    return height(todoId);
}

// canBeSubtaskOf mirrors the server's check: childId may move under parentId when that is a
// change, forms no cycle and stays within MAX_TREE_DEPTH. todos must be the channel's full
// list, completed todos included, or a cycle through a hidden todo goes unnoticed.
export function canBeSubtaskOf(todos: Todo[], childId: string, parentId: string): boolean {
    const child = todos.find((todo) => todo.id === childId);
    if (!child || childId === parentId || child.parent_id === parentId || !todos.some((todo) => todo.id === parentId)) {
        return false;
    }
    if (ancestorIds(todos, parentId).has(childId)) {
        return false;
    }
    return level(todos, parentId) + subtreeHeight(todos, childId) <= MAX_TREE_DEPTH;
}

export function descendantIds(todos: Todo[], todoId: string): Set<string> {
    const children = new Map<string, string[]>();
    for (const todo of todos) {
        if (todo.parent_id) {
            children.set(todo.parent_id, [...(children.get(todo.parent_id) ?? []), todo.id]);
        }
    }
    const result = new Set<string>();
    const pending = [...(children.get(todoId) ?? [])];
    while (pending.length) {
        const id = pending.shift();
        if (!id || id === todoId || result.has(id)) {
            continue;
        }
        result.add(id);
        pending.push(...(children.get(id) ?? []));
    }
    return result;
}
