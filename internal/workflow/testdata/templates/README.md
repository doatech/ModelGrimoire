# The common ComfyUI templates

One workflow for each common kind of ComfyUI template, written by us in ComfyUI's UI format
(`make_templates.py` writes them; none is copied from ComfyUI), and two pictures' parameters,
A1111's and Forge's. Beside each, `.want` is what it should list against the generated library
in `templates_test.go`: `name | kind | state | where`, nodes that are off last. Each `.want`
was checked by hand; `go test -run TestTheCommonTemplatesListTheirModels ./internal/workflow
-args -update` writes them again from what they list, to be checked again.
