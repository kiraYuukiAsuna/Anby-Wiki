
# OAuthTokenResponse


## Properties

Name | Type
------------ | -------------
`grantId` | string
`tokenType` | string
`accessToken` | string
`expiresIn` | number
`refreshToken` | string
`refreshExpiresIn` | number
`scope` | string
`actorId` | string
`actorType` | string
`wikiId` | string
`wikiName` | string
`mainNamespaceId` | string
`displayName` | string
`clientId` | string

## Example

```typescript
import type { OAuthTokenResponse } from ''

// TODO: Update the object below with actual values
const example = {
  "grantId": null,
  "tokenType": null,
  "accessToken": null,
  "expiresIn": null,
  "refreshToken": null,
  "refreshExpiresIn": null,
  "scope": null,
  "actorId": null,
  "actorType": null,
  "wikiId": null,
  "wikiName": null,
  "mainNamespaceId": null,
  "displayName": null,
  "clientId": null,
} satisfies OAuthTokenResponse

console.log(example)

// Convert the instance to a JSON string
const exampleJSON: string = JSON.stringify(example)
console.log(exampleJSON)

// Parse the JSON string back to an object
const exampleParsed = JSON.parse(exampleJSON) as OAuthTokenResponse
console.log(exampleParsed)
```

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


