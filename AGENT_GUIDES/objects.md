# Objects: Model Before Coding

What to settle about the objects before writing a feature ([axioms 1 to 4](axioms.md#the-model)). Vocabulary: [glossary](../docs/reference/glossary.md).

## Four Questions

Before writing any feature, answer these questions in the ticket or the PR description. No clear answer means the feature is not ready to be coded.

1. **Which objects does it involve?** Name them with the words the operator uses. Reuse an existing domain type before adding one.
2. **Which object owns each new property?** Test it with a counter-example: if two values can exist for the same object, the property belongs to another one. Example: OpenCode uses one provider with an API key and another through a local address, so the way in belongs to the subscription, not to the tool.
3. **What are its possible values?** A closed list is a named Go type in `server/internal/domain/`, with its states and its allowed transitions.
4. **What is the single rule that uses it?** One pure function in the domain decides; screens, API and connector read its answer.

- **No special case by name**: code never branches on a tool, provider or model name to obtain a behavior. The tool or provider *declares* what it supports (sheet, capability, adapter interface), and the code reads the declaration.
- **An exception is a missing property**: when a case does not fit, extend the model instead of adding an `if`.
