# Composition patterns with code

This file holds the worked code for the rules in `SKILL.md`. Each section has the ID of its rule. The code shows the shape of each pattern, so adapt the names to the resource.

## Contents

- CP-2: status map next to the type
- CP-3: list page shell with slots
- CP-4: AsyncList in place of a render ternary
- CP-5: custom hook for a delete flow
- CP-7: filter counts from data

## CP-2: status map next to the type

A page that declares its own maps looks like this:

```ts
// posts.tsx
const STATUS_CLASS: Record<PostStatus, string> = { draft: "statusDraft", ... };
const STATUS_LABELS: Record<PostStatus, string> = { draft: "Draft", ... };
```

Put one typed config next to the type in `src/types/post.ts` instead:

```ts
export const POST_STATUS_META: Record<PostStatus, { label: string; variant: BadgeProps["variant"] }> = {
  draft: { label: "Draft", variant: "default" },
  scheduled: { label: "Scheduled", variant: "secondary" },
  ...
};
```

The quiet `Badge` variants are `default`, `primary`, `secondary`, `outline`, `success`, `warning` and `error`. The page renders `<StatusBadge meta={POST_STATUS_META[post.status]} />`. The badge component owns the class mapping.

## CP-3: list page shell with slots

The route hands concrete elements to the shell. The shell does not know about posts or blogs.

```tsx
<ResourceListPage
  topbar={{ title: "Posts", createHref: "/posts/new", createLabel: "Create Post" }}
  hero={<PostsHero count={postCount} />}
  filters={<FilterTabs ... />}
  data={{ loading, items: posts, hasActiveFilter }}
  emptyState={<PostsEmptyState hasFilter={hasActiveFilter} onClear={...} />}
  renderItem={(post, i) => <PostRow post={post} index={i} onDelete={setDeleteTargetId} />}
/>
```

The shell owns the flex scaffold, the `motion.div` animation, the loader, the branch between empty, filtered empty and list, and the `<Stack>` rhythm. The route owns the resource, the copy and the row.

## CP-4: AsyncList in place of a render ternary

A page with a four-branch ternary looks like this:

```tsx
{loading ? <Spinner/>
  : items.length === 0 && hasFilter ? <EmptyFiltered/>
  : items.length === 0 ? <Empty/>
  : <List/>}
```

Put the branches in `AsyncList`, which uses a render prop:

```tsx
<AsyncList
  loading={loading}
  loadingFallback={<HinzelLoader label={copy.loading} />}
  items={items}
  empty={<EmptyState .../>}
  emptyFiltered={<EmptyState .../>}
  hasActiveFilter={hasFilter}
>
  {(item, i) => <Row ... />}
</AsyncList>
```

## CP-5: custom hook for a delete flow

A page that wires the flow by hand looks like this:

```tsx
const [deleteTargetId, setDeleteTargetId] = useState<string | null>(null);
const { notify } = useNotify();
const handleDeleteConfirm = useCallback(async () => {
  if (!deleteTargetId) return;
  try { await deleteX(deleteTargetId); setDeleteTargetId(null);
        notify({ status: "success", title: "X deleted" }); refetch();
  } catch { notify({ status: "error", title: "Couldn't delete X", ... }); }
}, [...]);
// ...then a hand-wired Dialog at the bottom...
```

Use the hook instead:

```tsx
const deleteFlow = useConfirmableDelete({
  mutate: deletePost,
  onSuccess: refetch,
  copy: { successTitle: "Post deleted", errorTitle: "Couldn't delete post", errorBody: "Please try again." },
});
// deleteFlow = { target, request(item), cancel, confirm, isLoading, isOpen }
```

The page renders `<ConfirmDeleteModal {...deleteFlow} />` on one line.

## CP-7: filter counts from data

A page with a ternary chain looks like this:

```ts
count: f.id === "" ? postCount
     : f.id === "draft" ? draftCount
     : f.id === "scheduled" ? scheduledCount
     : f.id === "published" ? publishedCount : failedCount,
```

Compute the counts one time instead:

```ts
const countsByStatus = useMemo(
  () => countBy(allPosts, p => p.status),
  [allPosts],
);
const filterItems = FILTER_KEYS.map(f => ({
  ...f,
  count: f.id === "" ? allPosts.length : (countsByStatus[f.id] ?? 0),
}));
```
