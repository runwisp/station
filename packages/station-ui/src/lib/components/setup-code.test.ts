import { expect, test } from "bun:test";
import { setupCode } from "./setup-code.js";

test("setupCode takes the code from a link, a log line or the bare code", () => {
    expect(setupCode("http://localhost:8787/signup?setup=ABC123")).toBe("ABC123");
    expect(setupCode("  https://st.example.com/signup?x=1&setup=ABC123#top ")).toBe("ABC123");
    expect(
        setupCode(
            '... owner) account service=station url="http://localhost:8787/signup?setup=ABC123"',
        ),
    ).toBe("ABC123");
    expect(setupCode(" ABC123 ")).toBe("ABC123");
    expect(setupCode("   ")).toBe("");
});
