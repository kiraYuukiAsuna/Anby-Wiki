
# OAuthIntrospectResponse


## Properties

Name | Type
------------ | -------------
`active` | boolean
`scope` | string
`clientId` | string
`sub` | string
`tokenType` | string
`exp` | number
`iat` | number
`jti` | string
`actorType` | string
`wikiId` | string

## Example

```typescript
import type { OAuthIntrospectResponse } from ''

// TODO: Update the object below with actual values
const example = {
  "active": null,
  "scope": null,
  "clientId": null,
  "sub": null,
  "tokenType": null,
  "exp": null,
  "iat": null,
  "jti": null,
  "actorType": null,
  "wikiId": null,
} satisfies OAuthIntrospectResponse

console.log(example)

// Convert the instance to a JSON string
const exampleJSON: string = JSON.stringify(example)
console.log(exampleJSON)

// Parse the JSON string back to an object
const exampleParsed = JSON.parse(exampleJSON) as OAuthIntrospectResponse
console.log(exampleParsed)
```

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


