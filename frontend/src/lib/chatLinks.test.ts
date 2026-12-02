import { describe, expect, it } from "vitest";
import { browserHref, linkParts } from "./chatLinks";

describe("chat links", () => {
  it("keeps the address and leaves the sentence punctuation", () => {
    expect(linkParts("看 https://example.com/a。还有 www.cats.dev/x")).toEqual([
      { text: "看 " },
      { text: "https://example.com/a", href: "https://example.com/a" },
      { text: "。还有 " },
      { text: "www.cats.dev/x", href: "https://www.cats.dev/x" },
    ]);
  });

  it("opens a bare site, a LAN address, and localhost", () => {
    expect(browserHref("example.com/docs")).toBe("https://example.com/docs");
    expect(browserHref("192.168.1.8:8080/app")).toBe("http://192.168.1.8:8080/app");
    expect(browserHref("localhost:5173")).toBe("http://localhost:5173/");
  });

  it("does not link a file name or an email", () => {
    expect(linkParts("pic.png and me@example.com")).toEqual([{ text: "pic.png and me@example.com" }]);
  });
});
