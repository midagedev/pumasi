import { test } from "node:test";
import assert from "node:assert/strict";
import { pickLang, message, dicts } from "../src/lib/i18n.ts";
import { en } from "../src/i18n/en.ts";

test("the language: ?lang=, then the one chosen before, then the browser's", () => {
  assert.equal(pickLang("ko", "en", ["en-US"]), "ko");
  assert.equal(pickLang("xx", "ko", ["en-US"]), "ko");
  assert.equal(pickLang(null, null, ["fr-FR", "ko-KR"]), "ko");
  assert.equal(pickLang(null, null, ["en-GB", "ko"]), "en");
  assert.equal(pickLang(null, null, ["fr"]), "en");
  assert.equal(pickLang(null, null, []), "en");
});

test("both languages have every key, and every Korean placeholder is one English has", () => {
  const keys = Object.keys(en).sort();
  assert.deepEqual(Object.keys(dicts.ko).sort(), keys);
  for (const k of keys) {
    const e = en[k as keyof typeof en], o = dicts.ko[k as keyof typeof en];
    if (typeof e !== "string" || typeof o !== "string") continue;
    const ph = (s: string) => (s.match(/\{\w+\}/g) || []).sort().join();
    assert.equal(ph(o), ph(e), k);
  }
});

test("a message fills its placeholders and plurals, and keeps one it was not given", () => {
  assert.equal(message("en", "line.done", { d: 2, n: 5 }), "2 of 5 done");
  assert.equal(message("ko", "line.done", { d: 2, n: 5 }), "5개 중 2개 끝");
  assert.equal(message("en", "sec.p24.times", { n: 1 }), "1 time");
  assert.equal(message("en", "sec.p24.times", { n: 3 }), "3 times");
  assert.equal(message("en", "host.of", {}), "of {v}");
});
