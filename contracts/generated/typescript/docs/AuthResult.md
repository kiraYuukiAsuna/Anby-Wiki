
# AuthResult


## Properties

Name | Type
------------ | -------------
`mfaRequired` | boolean
`challengeToken` | string
`actorId` | string
`wikiId` | string
`wikiName` | string
`mainNamespaceId` | string
`displayName` | string
`tokenType` | string
`accessToken` | string
`expiresIn` | number
`refreshToken` | string
`refreshExpiresIn` | number
`scope` | string

## Example

```typescript
import type { AuthResult } from ''

// TODO: Update the object below with actual values
const example = {
  "mfaRequired": null,
  "challengeToken": null,
  "actorId": null,
  "wikiId": null,
  "wikiName": null,
  "mainNamespaceId": null,
  "displayName": null,
  "tokenType": null,
  "accessToken": null,
  "expiresIn": null,
  "refreshToken": null,
  "refreshExpiresIn": null,
  "scope": null,
} satisfies AuthResult

console.log(example)

// Convert the instance to a JSON string
const exampleJSON: string = JSON.stringify(example)
console.log(exampleJSON)

// Parse the JSON string back to an object
const exampleParsed = JSON.parse(exampleJSON) as AuthResult
console.log(exampleParsed)
```

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


