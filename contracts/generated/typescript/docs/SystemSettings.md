
# SystemSettings


## Properties

Name | Type
------------ | -------------
`registrationEnabled` | boolean
`accessTokenTtlSeconds` | number
`refreshTokenTtlSeconds` | number
`updatedAt` | Date

## Example

```typescript
import type { SystemSettings } from ''

// TODO: Update the object below with actual values
const example = {
  "registrationEnabled": null,
  "accessTokenTtlSeconds": null,
  "refreshTokenTtlSeconds": null,
  "updatedAt": null,
} satisfies SystemSettings

console.log(example)

// Convert the instance to a JSON string
const exampleJSON: string = JSON.stringify(example)
console.log(exampleJSON)

// Parse the JSON string back to an object
const exampleParsed = JSON.parse(exampleJSON) as SystemSettings
console.log(exampleParsed)
```

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


