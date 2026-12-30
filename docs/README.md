# Docs

Each file says what it owns. Before changing an area, read the sections that own it, found by
the files' headings (`grep -n '^#' docs/*.md`); no doc needs reading whole.

| File | Owns | Change it when |
|---|---|---|
| [spec.md](spec.md) | What the app does: behaviour, numbers, formats | behaviour changes |
| [design.md](design.md) | How it looks and feels: screens, keys, visual language | the UI's look or flow changes |
| [architecture.md](architecture.md) | How the code is organised: packages, layers, lifecycle, storage, network | structure changes |
| [api.md](api.md) | The contract between the UI and the server: conventions, errors, events; where each route and shape is in the code | a convention, an error or an event changes |
| [frontend.md](frontend.md) | How the UI code is built: layers, modules, state, rendering, the stage, motion, CSS, tests | UI structure changes |
| [security.md](security.md) | Threats and the controls against them; the checklist for every change | a risk or control changes |
| [performance.md](performance.md) | Budgets and the rules that keep them | a budget or rule changes |
| [ui-glossary.md](ui-glossary.md) | The one term for each concept in the UI's words | a concept gets a label, or a label changes |
| [conventions.md](conventions.md) | How we write code, tests, text, commits and issues; when CI runs; how a change is reviewed | we agree on a new habit |
| [agents/review.md](agents/review.md) | The brief a reviewer is given: what to look for, how to prove it, what to answer | a finding shows the brief missed something |
| [decisions.md](decisions.md) | The founding choices and what was turned down | a founding choice changes (rare) |
| [install.md](install.md) | How a person installs and starts the app on Windows, Linux and a GPU server | that changes |
| [picture-credits.md](picture-credits.md) | Who made the pictures in the README's screenshot | the screenshot does |
| [roadmap.md](roadmap.md) | Where the project is and what comes next | the plan changes |

design.md names boards of the maintainer's private design canvas; contributing doesn't need them.
