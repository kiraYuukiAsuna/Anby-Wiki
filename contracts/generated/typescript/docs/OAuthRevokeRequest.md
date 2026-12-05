
# OAuthRevokeRequest


## Properties

Name | Type
------------ | -------------
`clientId` | string
`clientSecret` | string
`token` | string
`tokenTypeHint` | string

## Example

```typescript
import type { OAuthRevokeRequest } from ''

// TODO: Update the object below with actual values
const example = {
  "clientId": null,
  "clientSecret": null,
  "token": null,
  "tokenTypeHint": null,
} satisfies OAuthRevokeRequest

console.log(example)

// Convert the instance to a JSON string
const exampleJSON: string = JSON.stringify(example)
console.log(exampleJSON)

// Parse the JSON string back to an object
const exampleParsed = JSON.parse(exampleJSON) as OAuthRevokeRequest
console.log(exampleParsed)
```

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


