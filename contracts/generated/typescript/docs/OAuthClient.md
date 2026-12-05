
# OAuthClient


## Properties

Name | Type
------------ | -------------
`clientId` | string
`name` | string
`description` | string
`clientType` | string
`secretPrefix` | string
`redirectUris` | Array&lt;string&gt;
`allowedScopes` | Array&lt;string&gt;
`allowedGrants` | Array&lt;string&gt;
`isFirstParty` | boolean
`status` | string
`createdAt` | Date
`updatedAt` | Date

## Example

```typescript
import type { OAuthClient } from ''

// TODO: Update the object below with actual values
const example = {
  "clientId": null,
  "name": null,
  "description": null,
  "clientType": null,
  "secretPrefix": null,
  "redirectUris": null,
  "allowedScopes": null,
  "allowedGrants": null,
  "isFirstParty": null,
  "status": null,
  "createdAt": null,
  "updatedAt": null,
} satisfies OAuthClient

console.log(example)

// Convert the instance to a JSON string
const exampleJSON: string = JSON.stringify(example)
console.log(exampleJSON)

// Parse the JSON string back to an object
const exampleParsed = JSON.parse(exampleJSON) as OAuthClient
console.log(exampleParsed)
```

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


