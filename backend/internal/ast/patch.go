// 纯函数 Patch：v1 最小操作集。
//
// ApplyPatch 不修改输入文档（深拷贝语义），返回应用后的新文档；
// 结果经 Validate 校验，容器规则（如 list 只容 list_item）由 Schema 裁决。
package ast

import (
	"fmt"
	"slices"
)

// PatchOpType 是 v1 支持的 Patch 操作。
type PatchOpType string

const (
	// OpReplaceBlock 用 Block 整体替换 ID 指定的 Block（ID 可变）。
	OpReplaceBlock PatchOpType = "replace_block"
	// OpInsertBlock 在 ParentID（空串表示文档顶层）的 Index 处插入 Block。
	OpInsertBlock PatchOpType = "insert_block"
	// OpDeleteBlock 删除 ID 指定的 Block 及其子树。
	OpDeleteBlock PatchOpType = "delete_block"
	// OpMoveBlock 将 ID 指定的 Block 移动到 ParentID（空串表示文档顶层）的
	// Index 处；Index 指摘除该 Block 之后新父 children 中的目标下标。
	OpMoveBlock PatchOpType = "move_block"
)

// Patch 是单个 Patch 操作。各操作使用的字段：
//   - replace_block：ID + Block；
//   - insert_block：ParentID + Index + Block；
//   - delete_block：ID；
//   - move_block：ID + ParentID + Index。
type Patch struct {
	Op       PatchOpType
	ID       string
	ParentID string
	Index    int
	Block    *Block
}

// PatchError 是 ApplyPatch 返回的错误，带操作与原因。
type PatchError struct {
	Op     PatchOpType
	Reason string
	// Err 是底层错误（如结果未通过 Schema 校验），可为 nil。
	Err error
}

func (e *PatchError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("ast: patch %s 失败: %s: %v", e.Op, e.Reason, e.Err)
	}
	return fmt.Sprintf("ast: patch %s 失败: %s", e.Op, e.Reason)
}

func (e *PatchError) Unwrap() error { return e.Err }

func patchErrorf(op PatchOpType, format string, args ...any) *PatchError {
	return &PatchError{Op: op, Reason: fmt.Sprintf(format, args...)}
}

// ApplyPatch 将 p 应用到 doc 的深拷贝上，返回新文档；doc 本身不被修改。
// 目标/父 Block 不存在、索引越界、结果破坏容器规则或 Schema 时返回 *PatchError。
func ApplyPatch(doc *Document, p Patch) (*Document, error) {
	if doc == nil {
		return nil, patchErrorf(p.Op, "输入文档为 nil")
	}
	return ApplyPatches(doc, []Patch{p})
}

// ApplyPatches 将一组有序 Patch 依次应用到 doc 的单次深拷贝上，并在末尾统一执行一次
// AST v1 Schema 校验；doc 本身不被修改，任一步失败都不返回部分结果。
func ApplyPatches(doc *Document, patches []Patch) (*Document, error) {
	var firstOp PatchOpType
	if len(patches) > 0 {
		firstOp = patches[0].Op
	}
	if doc == nil {
		return nil, patchErrorf(firstOp, "输入文档为 nil")
	}
	out := CloneDocument(doc)
	lastOp := firstOp
	for _, p := range patches {
		lastOp = p.Op
		if err := ApplyPatchInPlace(out, p); err != nil {
			return nil, err
		}
	}
	if err := Validate(out); err != nil {
		return nil, &PatchError{Op: lastOp, Reason: "结果未通过 AST v1 Schema 校验", Err: err}
	}
	return out, nil
}

// ApplyPatchInPlace 在调用方已独占持有的 doc 副本上原地执行单个结构 Patch（会深拷贝
// 新插入/替换的 Block 以隔离入参别名），不做整篇文档的 JSON Schema 校验。
func ApplyPatchInPlace(doc *Document, p Patch) error {
	if doc == nil {
		return patchErrorf(p.Op, "输入文档为 nil")
	}
	switch p.Op {
	case OpReplaceBlock:
		return applyReplace(doc, p)
	case OpInsertBlock:
		return applyInsert(doc, p)
	case OpDeleteBlock:
		return applyDelete(doc, p)
	case OpMoveBlock:
		return applyMove(doc, p)
	default:
		return patchErrorf(p.Op, "未知操作 %q", string(p.Op))
	}
}

func applyReplace(doc *Document, p Patch) error {
	if p.Block == nil {
		return patchErrorf(p.Op, "缺少替换 Block")
	}
	loc, ok := FindBlock(doc, p.ID)
	if !ok {
		return patchErrorf(p.Op, "目标 Block 不存在: %s", p.ID)
	}
	(*siblingsOf(doc, loc))[loc.Index] = CloneBlock(p.Block)
	return nil
}

func applyInsert(doc *Document, p Patch) error {
	if p.Block == nil {
		return patchErrorf(p.Op, "缺少插入 Block")
	}
	parent, err := findParent(doc, p.Op, p.ParentID)
	if err != nil {
		return err
	}
	children := childrenOf(doc, parent)
	if p.Index < 0 || p.Index > len(*children) {
		return patchErrorf(p.Op, "索引越界: index=%d, children 长度=%d", p.Index, len(*children))
	}
	*children = insertAt(*children, p.Index, CloneBlock(p.Block))
	return nil
}

func applyDelete(doc *Document, p Patch) error {
	loc, ok := FindBlock(doc, p.ID)
	if !ok {
		return patchErrorf(p.Op, "目标 Block 不存在: %s", p.ID)
	}
	siblings := siblingsOf(doc, loc)
	*siblings = append((*siblings)[:loc.Index], (*siblings)[loc.Index+1:]...)
	return nil
}

func applyMove(doc *Document, p Patch) error {
	loc, ok := FindBlock(doc, p.ID)
	if !ok {
		return patchErrorf(p.Op, "目标 Block 不存在: %s", p.ID)
	}
	// 先摘除：移动到自身子树内时，目标父已随子树脱离文档，findParent 报父不存在。
	// 任一步校验失败时先回滚摘除，避免 ApplyPatchInPlace 破坏调用方 Document。
	moving := loc.Block
	siblings := siblingsOf(doc, loc)
	*siblings = append((*siblings)[:loc.Index], (*siblings)[loc.Index+1:]...)
	restore := func() {
		*siblings = insertAt(*siblings, loc.Index, moving)
	}

	parent, err := findParent(doc, p.Op, p.ParentID)
	if err != nil {
		restore()
		return err
	}
	children := childrenOf(doc, parent)
	if p.Index < 0 || p.Index > len(*children) {
		restore()
		return patchErrorf(p.Op, "索引越界: index=%d, children 长度=%d", p.Index, len(*children))
	}
	*children = insertAt(*children, p.Index, moving)
	return nil
}

// findParent 按 ParentID 定位父 Block；空串表示文档顶层（返回 nil parent）。
func findParent(doc *Document, op PatchOpType, parentID string) (*Block, error) {
	if parentID == "" {
		return nil, nil
	}
	loc, ok := FindBlock(doc, parentID)
	if !ok {
		return nil, patchErrorf(op, "父 Block 不存在: %s", parentID)
	}
	return loc.Block, nil
}

// childrenOf 返回父 children 切片的指针；parent 为 nil 时指向文档顶层。
func childrenOf(doc *Document, parent *Block) *[]*Block {
	if parent == nil {
		return &doc.Children
	}
	return &parent.Children
}

// siblingsOf 返回 loc.Block 所在 children 切片的指针。
func siblingsOf(doc *Document, loc *Location) *[]*Block {
	return childrenOf(doc, loc.Parent)
}

func insertAt(s []*Block, i int, b *Block) []*Block {
	s = append(s, nil)
	copy(s[i+1:], s[i:])
	s[i] = b
	return s
}

// CloneDocument 在内存中深拷贝 Document，不经过 JSON 编解码往返。
func CloneDocument(doc *Document) *Document {
	if doc == nil {
		return nil
	}
	out := *doc
	out.Children = cloneBlocks(doc.Children)
	return &out
}

// CloneBlock 在内存中深拷贝单个 Block 及其子树。
func CloneBlock(b *Block) *Block {
	if b == nil {
		return nil
	}
	out := *b
	if b.Checked != nil {
		v := *b.Checked
		out.Checked = &v
	}
	if b.DurationSeconds != nil {
		v := *b.DurationSeconds
		out.DurationSeconds = &v
	}
	if b.Items != nil {
		out.Items = slices.Clone(b.Items)
	}
	if b.Actions != nil {
		out.Actions = make([]ButtonAction, len(b.Actions))
		for i, a := range b.Actions {
			ac := a
			ac.Blocks = cloneBlocks(a.Blocks)
			ac.Payload = slices.Clone(a.Payload)
			out.Actions[i] = ac
		}
	}
	out.DisplayConfig = slices.Clone(b.DisplayConfig)
	out.Content = slices.Clone(b.Content)
	out.Children = cloneBlocks(b.Children)
	return &out
}

func cloneBlocks(blocks []*Block) []*Block {
	if blocks == nil {
		return nil
	}
	out := make([]*Block, len(blocks))
	for i, b := range blocks {
		out[i] = CloneBlock(b)
	}
	return out
}
