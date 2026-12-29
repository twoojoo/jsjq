// Helpers available to every filter. Prototype methods are not enumerable, so
// they never leak into for...in loops, and input properties override them.
(function () {
	"use strict";

	function define(proto, methods) {
		for (const name of Object.keys(methods)) {
			Object.defineProperty(proto, name, {
				value: methods[name],
				writable: true,
				configurable: true,
				enumerable: false,
			});
		}
	}

	const stringify = JSON.stringify;

	define(Object.prototype, {
		listKeys() { return Object.keys(this); },
		listValues() { return Object.values(this); },
		listEntries() { return Object.entries(this); },
		stringify(...args) { return stringify(this, ...args); },
	});

	define(Array.prototype, {
		compact() { return Array.from(new Set(this)); },
	});

	const { input, hasInput } = this.__host;
	delete this.__host;

	define(globalThis, {
		input,
		inputs: function* () { while (hasInput()) yield input(); },
		error(value) { throw value; },
	});
})
