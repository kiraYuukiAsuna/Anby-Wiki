
# UpdateSystemSettingsRequest


## Properties

Name | Type
------------ | -------------
`registrationEnabled` | boolean
`accessTokenTtlSeconds` | number
`refreshTokenTtlSeconds` | number
`password` | string
`code` | string

## Example

```typescript
import type { UpdateSystemSettingsRequest } from ''

// TODO: Update the object below with actual values
const example = {
  "registrationEnabled": null,
  "accessTokenTtlSeconds": null,
  "refreshTokenTtlSeconds": null,
  "password": null,
  "code": null,
} satisfies UpdateSystemSettingsRequest

console.log(example)

// Convert the instance to a JSON string
const exampleJSON: string = JSON.stringify(example)
console.log(exampleJSON)

// Parse the JSON string back to an object
const exampleParsed = JSON.parse(exampleJSON) as UpdateSystemSettingsRequest
console.log(exampleParsed)
```

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


