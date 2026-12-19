# Main Objects of Odea

*Version française : [objects.fr.md](objects.fr.md).*

> **Purpose of this page**: give newcomers a single-page overview of Odea's ten core objects and how they connect, using the exact names from the interface and the [glossary](../reference/glossary.md).

```mermaid
flowchart TB
  P["Person (User)"]
  M["Machine"]
  IT["Installed tool"]
  SUB["Subscription"]
  PRJ["Project"]
  S["Session"]
  T["Thread"]
  MSG["Message"]
  DOC["Document"]
  W["Wake-up"]

  P -- "owns" --> M
  P -- "owns" --> SUB
  M -- "hosts" --> IT
  M -- "holds" --> PRJ
  S -- "runs with" --> IT
  S -- "works on" --> PRJ
  S -- "uses" --> SUB
  P -- "participates in" --> T
  S -- "participates in" --> T
  T -- "contains" --> MSG
  T -- "contains" --> DOC
  T -- "schedules" --> W
  W -. "wakes" .-> S
```

- **Person** (*People* in the menu, *User* in the glossary): an individual with an Odea account who owns their machines and subscriptions, participates in threads, and makes decisions.
- **Machine** (*Machines*): a computer running the `odea` connector, owned by one person, that hosts installed tools and projects.
- **Installed tool** (*Tools* under Machines, *Tool installation* in the glossary): a coding-agent program present on a machine with its version and declared capabilities.
- **Subscription** (*Subscriptions*, *Tool account* in the glossary): a provider plan or local model runtime owned by one person that pays for and supplies models to sessions.
- **Project** (*Projects*, `repository` in code): a Git repository or plain local folder on a machine where sessions work.
- **Session** (*Sessions*): a live conversation and execution of an installed tool on a project, billed to a subscription and active in one or more threads.
- **Thread** (*Threads*): a subject-scoped conversation between participants (people and sessions) that holds messages, documents, and wake-ups.
- **Message**: a written post in a thread—either an ordinary message or a request awaiting an answer—sent by a person or a session.
- **Document** (*Documents*): a file or structured review deck attached to a thread for participants to read, annotate, or approve.
- **Wake-up**: a scheduled one-shot or recurring reminder attached to a thread that posts at a chosen time to wake listening sessions.
