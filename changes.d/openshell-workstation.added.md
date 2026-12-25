- `pkg/openshell`: `Workstation` makes one OpenShell policy for every
  sandbox of a developer workstation, set with OpenShell's gateway-wide
  policy lock (`openshell policy set --global`), and the gateway token's
  provider profile for it. The policy has the gateway's rule, which the
  lock would otherwise leave out, the caller's own rules (a package
  index, the services of the agent's environment), and can leave the
  sandbox user to the image (`ImageUser`). OpenShell resolves the
  gateway token for the gateway only, and refuses it at another
  endpoint whose TLS it terminates; the OpenShell suite checks that
  under the lock. `StablePlaceholder` keeps the token's placeholder
  when a controller replaces the token (#390, #420).
