
# OAuthAuthorizeDecisionRequest


## Properties

Name | Type
------------ | -------------
`clientId` | string
`redirectUri` | string
`responseType` | string
`scope` | string
`state` | string
`codeChallenge` | string
`codeChallengeMethod` | string
`decision` | string
`actorId` | string
`label` | string

## Example

```typescript
import type { OAuthAuthorizeDecisionRequest } from ''

// TODO: Update the object below with actual values
const example = {
  "clientId": null,
  "redirectUri": null,
  "responseType": null,
  "scope": null,
  "state": null,
  "codeChallenge": null,
  "codeChallengeMethod": null,
  "decision": null,
  "actorId": null,
  "label": null,
} satisfies OAuthAuthorizeDecisionRequest

console.log(example)

// Convert the instance to a JSON string
const exampleJSON: string = JSON.stringify(example)
console.log(exampleJSON)

// Parse the JSON string back to an object
const exampleParsed = JSON.parse(exampleJSON) as OAuthAuthorizeDecisionRequest
console.log(exampleParsed)
```

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


