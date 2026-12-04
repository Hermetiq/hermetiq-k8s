{{/* Profiles are complete independent trust configurations, never inherited. */}}
{{- define "hermetiq-core.jwtProfilesJSON" -}}
{{- $out := list -}}
{{- range $index, $profile := . -}}
{{- $copy := deepCopy $profile -}}
{{- if $profile.existingSecret -}}
{{- $_ := set $copy "jwksFile" (printf "/config/jwt-profiles/%d/jwks.json" $index) -}}
{{- end -}}
{{- $_ := unset $copy "existingSecret" -}}
{{- $_ := unset $copy "existingSecretKey" -}}
{{- $out = append $out $copy -}}
{{- end -}}
{{- toJson $out -}}
{{- end -}}

{{- define "hermetiq-core.jwtProfileVolumes" -}}
{{- range $index, $profile := . -}}
{{- if $profile.existingSecret }}
- name: jwt-profile-{{ $index }}
  secret:
    secretName: {{ $profile.existingSecret | quote }}
    items:
      - key: {{ default "jwks.json" $profile.existingSecretKey | quote }}
        path: jwks.json
{{- end -}}
{{- end -}}
{{- end -}}

{{- define "hermetiq-core.jwtProfileMounts" -}}
{{- range $index, $profile := . -}}
{{- if $profile.existingSecret }}
- name: jwt-profile-{{ $index }}
  mountPath: {{ printf "/config/jwt-profiles/%d" $index | quote }}
  readOnly: true
{{- end -}}
{{- end -}}
{{- end -}}

{{- define "hermetiq-core.validateJWTProfiles" -}}
{{- $names := dict -}}
{{- range . -}}
{{- $name := trim (default "" .name) -}}
{{- if or (not $name) (hasKey $names $name) -}}
{{- fail "JWT profiles require unique nonempty names" -}}
{{- end -}}
{{- $_ := set $names $name true -}}
{{- if or (not (trim (default "" .issuer))) (not .audiences) -}}
{{- fail "JWT profiles require issuer and audiences" -}}
{{- end -}}
{{- range .audiences -}}
{{- if not (trim (toString .)) -}}
{{- fail "JWT profile audiences entries must be nonempty" -}}
{{- end -}}
{{- end -}}
{{- if ne (len (compact (list (trim (default "" .jwksUrl)) (trim (default "" .jwksInline)) (trim (default "" .existingSecret))))) 1 -}}
{{- fail "each JWT profile requires exactly one jwksUrl, jwksInline, or existingSecret" -}}
{{- end -}}
{{- if not (has .credentialUse (list "browser" "build" "mcp")) -}}
{{- fail "JWT profile credentialUse must be browser, build or mcp" -}}
{{- end -}}
{{- if .classification -}}
{{- if ne .classification "entra" -}}
{{- fail "JWT profile classification must be entra" -}}
{{- end -}}
{{- if .principalKind -}}
{{- fail "JWT profile with classification entra must not set principalKind; the token's idtyp claim decides it" -}}
{{- end -}}
{{- if not (or .delegatedScope .applicationRole) -}}
{{- fail "JWT profile with classification entra requires delegatedScope or applicationRole" -}}
{{- end -}}
{{- if ne (default "" .userIdClaim) "oid" -}}
{{- fail "JWT profile with classification entra requires userIdClaim oid" -}}
{{- end -}}
{{- if not (regexMatch "^https://[^/]+/[^/]+/v2\\.0/?$" (default "" .issuer)) -}}
{{- fail "JWT profile with classification entra needs an issuer of the form https://login.microsoftonline.com/<tenant-id>/v2.0" -}}
{{- end -}}
{{- else -}}
{{- if not (has .principalKind (list "human" "service")) -}}
{{- fail "JWT profile principalKind must be human or service" -}}
{{- end -}}
{{- if or .delegatedScope .applicationRole -}}
{{- fail "JWT profile delegatedScope and applicationRole require classification entra" -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
