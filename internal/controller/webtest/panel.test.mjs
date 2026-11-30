// A poll redraws the panel: what the person was filling in stays.
// node --test internal/controller/webtest/
import test from "node:test";
import assert from "node:assert/strict";
import { markField, keepFields, putFields, clearFields } from "../web/classic/js/util.js";

// A field as the panel draws it, and a root to find fields in: enough of
// the DOM for the fields' values, caret and focus.
let focused = null;
function field(tag, props) {
  const f = { tagName: tag, type: "", value: "", checked: false, dataset: {}, ...props };
  f.focus = () => { focused = f; };
  if (tag !== "SELECT" && f.type !== "checkbox") {
    f.selectionStart = f.selectionEnd = f.value.length;
    f.setSelectionRange = (a, b) => { f.selectionStart = a; f.selectionEnd = b; };
  }
  return f;
}
const root = (fields) => ({ querySelectorAll: () => fields });
// the rule form as ruleForm draws it, fresh: nothing chosen
const ruleForm = () => [
  field("SELECT", { id: "rf-class", value: "" }), field("INPUT", { id: "rf-wf", type: "text", value: "" }),
  field("SELECT", { id: "rf-lv", value: "high" }), field("SELECT", { id: "rf-for", value: "2h" }),
  field("INPUT", { name: "writer", type: "text", value: "" }),
];

test("a rule half chosen survives a poll's redraw", () => {
  const before = ruleForm();
  const [cls, wf, lv] = before;
  // chosen by hand: a class, a level, a workflow being typed; the select has lost focus
  cls.value = "e2e"; markField({ target: cls });
  lv.value = "low"; markField({ target: lv });
  wf.value = "deploy-"; wf.selectionStart = wf.selectionEnd = 7; markField({ target: wf });
  focused = null;
  const kept = keepFields(root(before), wf);
  // the poll draws the form again, as new
  const after = ruleForm();
  putFields(root(after), kept);
  const [cls2, wf2, lv2, for2, writer2] = after;
  assert.equal(cls2.value, "e2e");
  assert.equal(lv2.value, "low");
  assert.equal(wf2.value, "deploy-");
  assert.equal(focused, wf2, "the field being typed in keeps the focus");
  assert.deepEqual([wf2.selectionStart, wf2.selectionEnd], [7, 7]);
  // fields nobody touched take what the new drawing says
  assert.equal(for2.value, "2h");
  assert.equal(writer2.value, "");
  // and stay marked, for the next poll
  assert.equal(keepFields(root(after), null).get("rf-class").value, "e2e");
});

test("fields not touched by hand follow the new drawing", () => {
  const before = ruleForm();
  before[3].value = "4h"; // set by the drawing, not marked
  const after = ruleForm();
  after[3].value = "1h";
  putFields(root(after), keepFields(root(before), null));
  assert.equal(after[3].value, "1h");
});

test("a rule that went through starts the form over", () => {
  const before = ruleForm();
  before[0].value = "e2e"; markField({ target: before[0] });
  clearFields(root(before));
  const after = ruleForm();
  putFields(root(after), keepFields(root(before), null));
  assert.equal(after[0].value, "");
});

test("only fields are marked, and only by their own events", () => {
  const button = { tagName: "BUTTON", dataset: {} };
  markField({ target: button });
  assert.equal(button.dataset.edited, undefined);
  markField(null);
  markField({});
});
