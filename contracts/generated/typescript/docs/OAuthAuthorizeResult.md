
# OAuthAuthorizeResult


## Properties

Name | Type
------------ | -------------
`redirectTo` | string
`code` | string
`state` | string
`expiresAt` | Date

## Example

```typescript
import type { OAuthAuthorizeResult } from ''

// TODO: Update the object below with actual values
const example = {
  "redirectTo": null,
  "code": null,
  "state": null,
  "expiresAt": null,
} satisfies OAuthAuthorizeResult

console.log(example)

// Convert the instance to a JSON string
const exampleJSON: string = JSON.stringify(example)
console.log(exampleJSON)

// Parse the JSON string back to an object
const exampleParsed = JSON.parse(exampleJSON) as OAuthAuthorizeResult
console.log(exampleParsed)
```

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


