package common

import (
	"bytes"
	"cmp"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"time"
	"unsafe"

	"github.com/QuantumNous/new-api/relaykit/dto"
)

// DeepCopy clones request data, leaving synchronization primitives zeroed.
func DeepCopy[T any](src *T) (*T, error) {
	if src == nil {
		return nil, fmt.Errorf("copy source cannot be nil")
	}
	if req, ok := any(src).(*dto.OpenAIResponsesRequest); ok {
		return any(cloneResponses(req)).(*T), nil
	}
	dst := new(T)
	var refs copyRefs
	refs.spans = refs.localSpans[:0]
	from, to := reflect.ValueOf(src), reflect.ValueOf(dst)
	refs.record(copyRef{typ: from.Type(), ptr: from.UnsafePointer()}, to, true)
	t := reflect.TypeFor[T]()
	refs.addSpan(from.UnsafePointer(), to.UnsafePointer(), t, 1, nil)
	plan := copyPlanFor(t)
	if plan.hasOwners {
		plan.allocOwners(from.Elem(), &refs)
		refs.prepareSpans()
	}
	plan.clone(to.Elem(), from.Elem(), &refs)
	return dst, nil
}

func cloneBytes[B ~[]byte](src B) B {
	b := bytes.Clone(src)
	return b[:len(b):len(b)]
}

// Keep sparse requests on the zero-initialized allocation. In particular,
// don't first copy the entire struct and overwrite borrowed slice headers.
func cloneResponses(src *dto.OpenAIResponsesRequest) *dto.OpenAIResponsesRequest {
	dst := new(dto.OpenAIResponsesRequest)
	if src.Model != "" {
		dst.Model = src.Model
	}
	if src.Input != nil {
		dst.Input = cloneBytes(src.Input)
	}
	if src.Include != nil {
		dst.Include = cloneBytes(src.Include)
	}
	if src.Conversation != nil {
		dst.Conversation = cloneBytes(src.Conversation)
	}
	if src.ContextManagement != nil {
		dst.ContextManagement = cloneBytes(src.ContextManagement)
	}
	if src.Instructions != nil {
		dst.Instructions = cloneBytes(src.Instructions)
	}
	if src.MaxOutputTokens != nil {
		dst.MaxOutputTokens = new(*src.MaxOutputTokens)
	}
	if src.TopLogProbs != nil {
		dst.TopLogProbs = new(*src.TopLogProbs)
	}
	if src.Metadata != nil {
		dst.Metadata = cloneBytes(src.Metadata)
	}
	if src.Moderation != nil {
		dst.Moderation = cloneBytes(src.Moderation)
	}
	if src.ParallelToolCalls != nil {
		dst.ParallelToolCalls = cloneBytes(src.ParallelToolCalls)
	}
	if src.FrequencyPenalty != nil {
		dst.FrequencyPenalty = cloneBytes(src.FrequencyPenalty)
	}
	if src.PresencePenalty != nil {
		dst.PresencePenalty = cloneBytes(src.PresencePenalty)
	}
	if src.PreviousResponseID != "" {
		dst.PreviousResponseID = src.PreviousResponseID
	}
	if src.Reasoning != nil {
		r := src.Reasoning
		dst.Reasoning = new(dto.Reasoning)
		if r.Effort != "" {
			dst.Reasoning.Effort = r.Effort
		}
		if r.Summary != "" {
			dst.Reasoning.Summary = r.Summary
		}
		if r.Mode != nil {
			dst.Reasoning.Mode = cloneBytes(r.Mode)
		}
		if r.Context != nil {
			dst.Reasoning.Context = cloneBytes(r.Context)
		}
	}
	if src.ServiceTier != "" {
		dst.ServiceTier = src.ServiceTier
	}
	if src.Store != nil {
		dst.Store = cloneBytes(src.Store)
	}
	if src.PromptCacheKey != nil {
		dst.PromptCacheKey = cloneBytes(src.PromptCacheKey)
	}
	if src.PromptCacheOptions != nil {
		dst.PromptCacheOptions = cloneBytes(src.PromptCacheOptions)
	}
	if src.PromptCacheRetention != nil {
		dst.PromptCacheRetention = cloneBytes(src.PromptCacheRetention)
	}
	if src.SafetyIdentifier != nil {
		dst.SafetyIdentifier = cloneBytes(src.SafetyIdentifier)
	}
	if src.StreamOptions != nil {
		dst.StreamOptions = new(*src.StreamOptions)
	}
	cloneStreamBool := func(p *bool) *bool {
		if src.StreamOptions != nil {
			if p == &src.StreamOptions.IncludeUsage {
				return &dst.StreamOptions.IncludeUsage
			}
			if p == &src.StreamOptions.IncludeObfuscation {
				return &dst.StreamOptions.IncludeObfuscation
			}
		}
		return new(*p)
	}
	if src.Stream != nil {
		dst.Stream = cloneStreamBool(src.Stream)
	}
	if src.Temperature != nil {
		dst.Temperature = new(*src.Temperature)
	}
	if src.Text != nil {
		dst.Text = cloneBytes(src.Text)
	}
	if src.ToolChoice != nil {
		dst.ToolChoice = cloneBytes(src.ToolChoice)
	}
	if src.Tools != nil {
		dst.Tools = cloneBytes(src.Tools)
	}
	if src.TopP != nil {
		if src.TopP == src.Temperature {
			dst.TopP = dst.Temperature
		} else {
			dst.TopP = new(*src.TopP)
		}
	}
	if src.Truncation != nil {
		dst.Truncation = cloneBytes(src.Truncation)
	}
	if src.User != nil {
		dst.User = cloneBytes(src.User)
	}
	if src.MaxToolCalls != nil {
		if src.MaxToolCalls == src.MaxOutputTokens {
			dst.MaxToolCalls = dst.MaxOutputTokens
		} else {
			dst.MaxToolCalls = new(*src.MaxToolCalls)
		}
	}
	if src.Prompt != nil {
		dst.Prompt = cloneBytes(src.Prompt)
	}
	if src.ClientMetadata != nil {
		dst.ClientMetadata = cloneBytes(src.ClientMetadata)
	}
	if src.EnableThinking != nil {
		dst.EnableThinking = cloneBytes(src.EnableThinking)
	}
	if src.ThinkingBudget != nil {
		dst.ThinkingBudget = cloneBytes(src.ThinkingBudget)
	}
	if src.ChatTemplateKwargs != nil {
		dst.ChatTemplateKwargs = cloneBytes(src.ChatTemplateKwargs)
	}
	if src.TopK != nil {
		dst.TopK = cloneBytes(src.TopK)
	}
	if src.MinP != nil {
		dst.MinP = cloneBytes(src.MinP)
	}
	if src.RepetitionPenalty != nil {
		dst.RepetitionPenalty = cloneBytes(src.RepetitionPenalty)
	}
	if src.Stop != nil {
		dst.Stop = cloneBytes(src.Stop)
	}
	if src.CacheSalt != nil {
		dst.CacheSalt = cloneBytes(src.CacheSalt)
	}
	if src.Preset != nil {
		dst.Preset = cloneBytes(src.Preset)
	}
	if src.ReasoningConversion != nil {
		r := src.ReasoningConversion
		c := new(dto.ReasoningConversionState)
		dst.ReasoningConversion = c
		if r.Mode != "" {
			c.Mode = r.Mode
		}
		if r.Effort != "" {
			c.Effort = r.Effort
		}
		if r.BudgetTokens != nil {
			if r.BudgetTokens == src.TopLogProbs {
				c.BudgetTokens = dst.TopLogProbs
			} else {
				c.BudgetTokens = new(*r.BudgetTokens)
			}
		}
		if r.IncludeThoughts != nil {
			if r.IncludeThoughts == src.Stream {
				c.IncludeThoughts = dst.Stream
			} else {
				c.IncludeThoughts = cloneStreamBool(r.IncludeThoughts)
			}
		}
	}
	return dst
}

type structPlan struct {
	kind        reflect.Kind
	fields      []copyField
	ownerFields []copyField
	hasOwners   bool
	key, elem   *structPlan
	private     bool
	byValue     bool
}

type copyField struct {
	index   int
	private bool
	plan    *structPlan
}

var copyPlans sync.Map

func init() {
	for _, t := range []reflect.Type{
		reflect.TypeFor[dto.GeneralOpenAIRequest](), reflect.TypeFor[dto.ClaudeRequest](),
		reflect.TypeFor[dto.GeminiChatRequest](), reflect.TypeFor[dto.ImageRequest](),
		reflect.TypeFor[dto.AudioRequest](), reflect.TypeFor[dto.EmbeddingRequest](),
		reflect.TypeFor[dto.RerankRequest](),
	} {
		copyPlanFor(t)
	}
}

// Build recursive graphs privately. Concurrent misses may build equivalent
// plans, but readers can only observe fully linked, immutable graphs.
func copyPlanFor(t reflect.Type) *structPlan {
	if cached, ok := copyPlans.Load(t); ok {
		return cached.(*structPlan)
	}
	pending := make(map[reflect.Type]*structPlan)
	plan := compileCopyPlan(t, pending)
	// Recursive plans can refer back to an unfinished struct. Propagate
	// reachability to a fixed point before publishing any of the plans.
	for changed := true; changed; {
		changed = false
		for _, p := range pending {
			if p.hasOwners {
				continue
			}
			switch p.kind {
			case reflect.Struct:
				p.hasOwners = slices.ContainsFunc(p.fields, func(f copyField) bool { return f.plan.hasOwners })
			case reflect.Map:
				p.hasOwners = p.key.hasOwners || p.elem.hasOwners
			case reflect.Pointer, reflect.Array:
				p.hasOwners = p.elem.hasOwners
			}
			changed = changed || p.hasOwners
		}
	}
	for _, p := range pending {
		for _, f := range p.fields {
			if f.plan.hasOwners {
				p.ownerFields = append(p.ownerFields, f)
			}
		}
	}
	for typ, p := range pending {
		copyPlans.LoadOrStore(typ, p)
	}
	return plan
}

func compileCopyPlan(t reflect.Type, pending map[reflect.Type]*structPlan) *structPlan {
	if p := pending[t]; p != nil {
		return p
	}
	if cached, ok := copyPlans.Load(t); ok {
		return cached.(*structPlan)
	}
	p := &structPlan{kind: t.Kind()}
	pending[t] = p
	switch p.kind {
	case reflect.Struct:
		if t.PkgPath() == "sync" || t.PkgPath() == "sync/atomic" {
			return p
		}
		if t == reflect.TypeFor[time.Time]() {
			// Location identity is part of time.Time equality and map hashing.
			p.byValue = true
			return p
		}
		for i := range t.NumField() {
			f := t.Field(i)
			field := copyField{i, !f.IsExported(), compileCopyPlan(f.Type, pending)}
			p.private = p.private || field.private
			p.fields = append(p.fields, field)
		}
	case reflect.Interface:
		p.hasOwners = true
	case reflect.Map:
		p.key = compileCopyPlan(t.Key(), pending)
		p.elem = compileCopyPlan(t.Elem(), pending)
	case reflect.Slice, reflect.Array, reflect.Pointer:
		p.elem = compileCopyPlan(t.Elem(), pending)
		if p.kind == reflect.Slice {
			p.hasOwners = t.Elem() != reflect.TypeFor[byte]()
		} else if p.kind == reflect.Pointer {
			p.hasOwners = p.elem.kind == reflect.Struct || p.elem.kind == reflect.Array
		}
	}
	return p
}

type copyRef struct {
	typ    reflect.Type
	ptr    unsafe.Pointer
	length int
}

func copyRefOf(src reflect.Value) copyRef {
	k := copyRef{typ: src.Type(), ptr: src.UnsafePointer()}
	if src.Kind() == reflect.Slice {
		k.length = src.Len()
	}
	return k
}

type copyEntry struct {
	dst    reflect.Value
	cloned bool
}

// A single span covers the entire backing allocation, including all inline
// fields and array elements. Only pointers actually followed need a copyRef.
type copySpan struct {
	srcStart uintptr
	elemSize uintptr
	count    int
	dstPtr   unsafe.Pointer
	elemType reflect.Type
	owner    *copyEntry // pending *struct or *array, possibly inside a later span
}

type copyRefs struct {
	keys   [8]copyRef
	values [8]copyEntry
	n      int
	more   map[copyRef]*copyEntry

	localSpans [8]copySpan
	spans      []copySpan
}

func (r *copyRefs) lookup(k copyRef) *copyEntry {
	for i := range r.n {
		if r.keys[i] == k {
			return &r.values[i]
		}
	}
	return r.more[k]
}

func (r *copyRefs) record(k copyRef, v reflect.Value, cloned bool) *copyEntry {
	if r.n < len(r.keys) {
		i := r.n
		r.n++
		r.keys[i], r.values[i] = k, copyEntry{v, cloned}
		return &r.values[i]
	}
	if r.more == nil {
		r.more = make(map[copyRef]*copyEntry)
	}
	entry := &copyEntry{v, cloned}
	r.more[k] = entry
	return entry
}

func (r *copyRefs) addSpan(src, dst unsafe.Pointer, typ reflect.Type, count int, owner *copyEntry) {
	if count == 0 || typ.Size() == 0 {
		return
	}
	r.spans = append(r.spans, copySpan{
		srcStart: uintptr(src), elemSize: typ.Size(), count: count,
		dstPtr: dst, elemType: typ, owner: owner,
	})
}

// An address alone is ambiguous: a struct, its first field and that field's
// first element can all start at offset zero. Only descend into inline values.
func matchesCopyLayout(t, target reflect.Type, offset uintptr) bool {
	if offset == 0 && t == target {
		return true
	}
	switch t.Kind() {
	case reflect.Struct:
		for i := range t.NumField() {
			f := t.Field(i)
			if offset < f.Offset {
				break
			}
			if offset-f.Offset < f.Type.Size() {
				return matchesCopyLayout(f.Type, target, offset-f.Offset)
			}
		}
	case reflect.Array:
		elem := t.Elem()
		return elem.Size() != 0 && matchesCopyLayout(elem, target, offset%elem.Size())
	}
	return false
}

func (s *copySpan) pointerAt(addr uintptr, target reflect.Type) reflect.Value {
	offset := addr - s.srcStart
	if offset >= uintptr(s.count)*s.elemSize || target.Size() == 0 ||
		!matchesCopyLayout(s.elemType, target, offset%s.elemSize) {
		return reflect.Value{}
	}
	return reflect.NewAt(target, unsafe.Add(s.dstPtr, offset))
}

// Resolve containing allocations first, regardless of traversal order. A
// pointer discovered via a map key may actually be a later slice's element.
func (r *copyRefs) prepareSpans() {
	slices.SortFunc(r.spans, func(a, b copySpan) int {
		if a.srcStart != b.srcStart {
			return cmp.Compare(a.srcStart, b.srcStart)
		}
		if n := cmp.Compare(uintptr(b.count)*b.elemSize, uintptr(a.count)*a.elemSize); n != 0 {
			return n
		}
		if (a.owner == nil) != (b.owner == nil) {
			if a.owner == nil {
				return -1
			}
			return 1
		}
		if a.elemType != b.elemType {
			if matchesCopyLayout(a.elemType, b.elemType, 0) {
				return -1
			}
			if matchesCopyLayout(b.elemType, a.elemType, 0) {
				return 1
			}
		}
		return 0
	})
	blocks := r.spans[:0]
	for _, s := range r.spans {
		if s.owner != nil {
			if len(blocks) > 0 {
				if alias := blocks[len(blocks)-1].pointerAt(s.srcStart, s.elemType); alias.IsValid() {
					s.owner.dst, s.owner.cloned = alias, true
					continue
				}
			}
			s.owner.dst = reflect.New(s.elemType)
			s.dstPtr = s.owner.dst.UnsafePointer()
		}
		blocks = append(blocks, s)
	}
	r.spans = blocks
}

func (r *copyRefs) interiorPointer(addr uintptr, target reflect.Type) reflect.Value {
	// Find the last block starting at or before addr.
	i, found := slices.BinarySearchFunc(r.spans, addr, func(s copySpan, addr uintptr) int {
		return cmp.Compare(s.srcStart, addr)
	})
	if !found {
		i--
	}
	if i < 0 {
		return reflect.Value{}
	}
	return r.spans[i].pointerAt(addr, target)
}

// Pass one visits only fields that can lead to an allocation. Register each
// reference before descending, so cycles also terminate during discovery.
func (p *structPlan) allocOwners(src reflect.Value, refs *copyRefs) {
	switch p.kind {
	case reflect.Struct:
		for _, f := range p.ownerFields {
			f.plan.allocOwners(src.Field(f.index), refs)
		}
	case reflect.Interface:
		if src.IsNil() {
			return
		}
		v := src.Elem()
		// Basic kinds and chan/func never have owners; skip the sync.Map load.
		if k := v.Kind(); k >= reflect.Bool && k <= reflect.Complex128 ||
			k == reflect.String || k == reflect.Chan || k == reflect.Func || k == reflect.UnsafePointer {
			return
		}
		if plan := copyPlanFor(v.Type()); plan.hasOwners {
			plan.allocOwners(v, refs)
		}
	case reflect.Array:
		for i := range src.Len() {
			p.elem.allocOwners(src.Index(i), refs)
		}
	case reflect.Pointer, reflect.Map, reflect.Slice:
		if src.IsNil() {
			return
		}
		k := copyRefOf(src)
		if refs.lookup(k) != nil {
			return
		}
		switch p.kind {
		case reflect.Pointer:
			entry := refs.record(k, reflect.Value{}, false)
			if p.elem.kind == reflect.Struct || p.elem.kind == reflect.Array {
				refs.addSpan(k.ptr, nil, k.typ.Elem(), 1, entry)
			}
			if p.elem.hasOwners {
				p.elem.allocOwners(src.Elem(), refs)
			}
		case reflect.Slice:
			dst := reflect.MakeSlice(k.typ, k.length, k.length)
			refs.record(k, dst, false)
			refs.addSpan(k.ptr, dst.UnsafePointer(), k.typ.Elem(), k.length, nil)
			if p.elem.hasOwners {
				for i := range k.length {
					p.elem.allocOwners(src.Index(i), refs)
				}
			}
		case reflect.Map:
			refs.record(k, reflect.MakeMapWithSize(k.typ, src.Len()), false)
			iter := src.MapRange()
			for iter.Next() {
				if p.key.hasOwners {
					p.key.allocOwners(iter.Key(), refs)
				}
				if p.elem.hasOwners {
					p.elem.allocOwners(iter.Value(), refs)
				}
			}
		}
	}
}

func (p *structPlan) clone(dst, src reflect.Value, refs *copyRefs) {
	switch p.kind {
	case reflect.Struct:
		if p.byValue {
			dst.Set(src)
			return
		}
		// Private fields need an addressable view of map and interface values.
		if p.private && !src.CanAddr() {
			tmp := reflect.New(src.Type()).Elem()
			tmp.Set(src)
			src = tmp
		}
		for _, f := range p.fields {
			s, d := src.Field(f.index), dst.Field(f.index)
			if f.private {
				s = reflect.NewAt(s.Type(), s.Addr().UnsafePointer()).Elem()
				d = reflect.NewAt(d.Type(), d.Addr().UnsafePointer()).Elem()
			}
			f.plan.clone(d, s, refs)
		}
	case reflect.Interface:
		if src.IsNil() {
			return
		}
		v := src.Elem()
		out := reflect.New(v.Type()).Elem()
		copyPlanFor(v.Type()).clone(out, v, refs)
		dst.Set(out)
	case reflect.Array:
		for i := range src.Len() {
			p.elem.clone(dst.Index(i), src.Index(i), refs)
		}
	case reflect.Pointer, reflect.Map, reflect.Slice:
		if src.IsNil() {
			return
		}
		k := copyRefOf(src)
		entry := refs.lookup(k)
		if entry != nil && entry.cloned {
			dst.Set(entry.dst)
			return
		}
		if entry == nil {
			entry = refs.record(k, reflect.Value{}, false)
		}
		// Mark before following children, including pointers back to this value.
		entry.cloned = true
		switch p.kind {
		case reflect.Pointer:
			if !entry.dst.IsValid() {
				if alias := refs.interiorPointer(uintptr(k.ptr), k.typ.Elem()); alias.IsValid() {
					entry.dst = alias
					dst.Set(alias)
					return
				}
				entry.dst = reflect.New(k.typ.Elem())
			}
			dst.Set(entry.dst)
			p.elem.clone(dst.Elem(), src.Elem(), refs)
		case reflect.Slice:
			if !p.hasOwners {
				dst.SetBytes(cloneBytes(src.Bytes()))
				entry.dst = dst
				return
			}
			dst.Set(entry.dst)
			for i := range k.length {
				p.elem.clone(dst.Index(i), src.Index(i), refs)
			}
		case reflect.Map:
			if !entry.dst.IsValid() {
				entry.dst = reflect.MakeMapWithSize(k.typ, src.Len())
			}
			dst.Set(entry.dst)
			iter := src.MapRange()
			for iter.Next() {
				key := reflect.New(src.Type().Key()).Elem()
				value := reflect.New(src.Type().Elem()).Elem()
				p.key.clone(key, iter.Key(), refs)
				p.elem.clone(value, iter.Value(), refs)
				dst.SetMapIndex(key, value)
			}
		}
	default:
		dst.Set(src)
	}
}
