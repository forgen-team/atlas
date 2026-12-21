package extract

import (
	"slices"
	"testing"
)

// useMutation({ mutationFn: postReceiptV2 }) is the hook calling the API
// function: the screen that mutates reaches the API through it.
func TestCallbackOptionIsCall(t *testing.T) {
	f := analyzeWith(t, "src/queries/mutations.ts", `import { postReceiptV2, api } from '../apis/desk';
import { useMutation, useQuery } from '@tanstack/react-query';
export const usePostReceiptV2Mutation = () => useMutation({ mutationFn: postReceiptV2, onSuccess: refresh });
export const useReceipts = () => useQuery({ queryKey: ['r'], queryFn: api.getReceipts });
`, deps{})
	var got []string
	for _, c := range f.calls {
		owner := "-"
		if c.owner >= 0 {
			owner = f.symbols[c.owner].qual
		}
		got = append(got, owner+" "+c.base+"."+c.name)
	}
	for _, want := range []string{"usePostReceiptV2Mutation .postReceiptV2", "useReceipts api.getReceipts"} {
		if !slices.Contains(got, want) {
			t.Errorf("calls %v lack %q", got, want)
		}
	}
	if slices.Contains(got, "usePostReceiptV2Mutation .refresh") {
		t.Errorf("an onSuccess callback is not the hook's work: %v", got)
	}
}

// A function a hook hands back (`const { mutate: save } = useSaveMutation()`,
// `const m = useSaveMutation(); m.mutate()`) runs the hook's work: the screen
// function calling it reaches what the hook calls.
func TestHookResultCallIsHookCall(t *testing.T) {
	f := analyzeWith(t, "src/views/Desk.ts", `import { useSaveMutation, useDropMutation } from '../queries/mutations';
import { helper } from '../utils';
const { mutate: save, isPending } = useSaveMutation(() => 1);
const drop = useDropMutation();
const plain = helper();
export const onSave = () => { save({ id: 1 }); };
export const onDrop = () => { drop.mutate({ id: 1 }); };
export const onPlain = () => { plain.run(); };
`, deps{})
	var got []string
	for _, c := range f.calls {
		owner := "-"
		if c.owner >= 0 {
			owner = f.symbols[c.owner].qual
		}
		got = append(got, owner+" "+c.base+"."+c.name)
	}
	for _, want := range []string{"onSave .useSaveMutation", "onDrop .useDropMutation"} {
		if !slices.Contains(got, want) {
			t.Errorf("calls %v lack %q", got, want)
		}
	}
	if slices.Contains(got, "onPlain .helper") {
		t.Errorf("only a hook's result runs the hook's work: %v", got)
	}
}
