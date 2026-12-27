# Sort Keys

The Sort Keys operator sorts maps by their keys (based on their string value). This operator does not do anything to arrays or scalars (so you can easily recursively apply it to all maps).

Sort is particularly useful for diffing two different yaml documents:

```bash
yq -i -P 'sort_keys(..)' file1.yml
yq -i -P 'sort_keys(..)' file2.yml
diff file1.yml file2.yml
```

An alias must follow its anchor. When alphabetical order would change which declaration an alias refers to, `sort_keys` keeps the required entries in order. This also applies to anchors inside arrays, mapping keys and values, and to names declared more than once. The final declaration of each name stays in effect for aliases after the selected map.

For strictly alphabetical keys with aliases expanded, use `explode(.) | sort_keys(..)`. If a merge would overwrite the only declaration of an anchor, expand each input with `explode(.)` before merging.

To force alphabetical order in a map while retaining aliases, use `sort_by(key | to_string)`. Its output may put an alias before its anchor.

For more advanced sorting, you can use the [sort_by](https://mikefarah.gitbook.io/yq/operators/sort) function on a map, and give it a custom function like `sort_by(key | downcase)`.


## Sort keys of map
Given a sample.yml file of:
```yaml
c: frog
a: blah
b: bing
```
then
```bash
yq 'sort_keys(.)' sample.yml
```
will output
```yaml
a: blah
b: bing
c: frog
```

## Sort a map containing an alias
Given a sample.yml file of:
```yaml
c: &c 0
a: *c
b: 2
```
then
```bash
yq 'sort_keys(.)' sample.yml
```
will output
```yaml
b: 2
c: &c 0
a: *c
```

## Sort keys recursively
Note the array elements are left unsorted, but maps inside arrays are sorted

Given a sample.yml file of:
```yaml
bParent:
  c: dog
  array:
    - 3
    - 1
    - 2
aParent:
  z: donkey
  x:
    - c: yum
      b: delish
    - b: ew
      a: apple
```
then
```bash
yq 'sort_keys(..)' sample.yml
```
will output
```yaml
aParent:
  x:
    - b: delish
      c: yum
    - a: apple
      b: ew
  z: donkey
bParent:
  array:
    - 3
    - 1
    - 2
  c: dog
```

